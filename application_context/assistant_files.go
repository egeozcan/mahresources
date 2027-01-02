package application_context

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"time"

	"github.com/spf13/afero"
	"gorm.io/gorm"

	"mahresources/models"
)

// Files of chats lie under a private root, which neither /files nor a resource's
// location reaches.
const assistantFileRoot = "_assistant"

const (
	// assistantDraftAge is how long an attached file waits for its message.
	assistantDraftAge      = 24 * time.Hour
	assistantSweepInterval = 6 * time.Hour
)

// ErrAssistantFileGone is a file that does not exist or is somebody else's.
var ErrAssistantFileGone = errors.New("this file does not exist any more")

// AttachAssistantFile keeps a file for a message that is still being written.
func (ctx *MahresourcesContext) AttachAssistantFile(parent context.Context, name string, data []byte) (*models.AssistantFile, error) {
	if ctx.actingUserID() == 0 {
		return nil, errAssistantNoOwner
	}
	prepared, err := PreparePluginAgentFile(parent, "", pluginAgentFileName(name), data)
	if err != nil {
		return nil, err
	}
	return ctx.keepAssistantFile(ctx.db, prepared, data, models.AssistantFile{})
}

// keepAssistantFile writes a prepared file, and its original if there is one, and its
// row, of which the caller gives the chat and the link. What a failure leaves on the disk
// goes with the next sweep.
func (ctx *MahresourcesContext) keepAssistantFile(db *gorm.DB, file *PluginAgentFile, original []byte, of models.AssistantFile) (*models.AssistantFile, error) {
	write := func(data []byte, ending string) (string, error) {
		location := path.Join(assistantFileRoot, newPluginAgentID()+ending)
		if err := ctx.fs.MkdirAll(assistantFileRoot, 0o700); err != nil {
			return "", err
		}
		return location, afero.WriteFile(ctx.fs, location, data, 0o600)
	}
	row := &models.AssistantFile{
		CreatedAt: time.Now(), UserID: ctx.actingUserID(), ChatID: of.ChatID, URL: of.URL, Name: file.Name, Kind: file.Kind,
		Size: file.Size, MediaType: file.MediaType, ResourceID: file.ResourceID,
	}
	out := file.Data
	if file.Kind == PluginAgentText {
		out, row.MediaType = []byte(file.Text), "text/plain; charset=utf-8"
	}
	row.SentSize = int64(len(out))
	var err error
	if row.Prepared, err = write(out, ""); err != nil {
		return nil, err
	}
	if original != nil {
		if row.Original, err = write(original, ".original"); err != nil {
			return nil, err
		}
	}
	return row, db.Create(row).Error
}

// AssistantFile is one of the person's files, or ErrAssistantFileGone.
func (ctx *MahresourcesContext) AssistantFile(id uint) (*models.AssistantFile, error) {
	var files []models.AssistantFile
	err := ctx.db.Where("id = ? AND user_id = ? AND user_id <> 0", id, ctx.actingUserID()).Limit(1).Find(&files).Error
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, ErrAssistantFileGone
	}
	return &files[0], nil
}

// ReadAssistantFile reads what lies at one of a file's two locations.
func (ctx *MahresourcesContext) ReadAssistantFile(location string) ([]byte, error) {
	f, err := ctx.fs.Open(location)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrAssistantFileGone
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, pluginAgentMaxUploadBytes+1))
}

// DetachAssistantFile drops a file whose message was not sent.
func (ctx *MahresourcesContext) DetachAssistantFile(id uint) error {
	file, err := ctx.AssistantFile(id)
	if err != nil {
		return err
	}
	result := ctx.db.Where("id = ? AND chat_id = 0", file.ID).Delete(&models.AssistantFile{})
	if result.Error == nil && result.RowsAffected > 0 {
		ctx.removeAssistantFiles([]models.AssistantFile{*file})
	}
	return result.Error
}

// removeAssistantFiles takes what deleted rows named off the disk. What it cannot
// remove stays for the sweep.
func (ctx *MahresourcesContext) removeAssistantFiles(files []models.AssistantFile) {
	for _, file := range files {
		for _, location := range []string{file.Original, file.Prepared} {
			if location == "" {
				continue
			}
			if err := ctx.fs.Remove(location); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("Warning: assistant: remove %s: %v", location, err)
			}
		}
	}
}

// claimAssistantFiles gives the files of a message that is being sent to its chat.
func (ctx *MahresourcesContext) claimAssistantFiles(tx *gorm.DB, chatID uint, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	result := tx.Model(&models.AssistantFile{}).Where("id IN ? AND user_id = ? AND chat_id = 0", ids, ctx.actingUserID()).Update("chat_id", chatID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(ids)) {
		return ErrAssistantFileGone
	}
	return nil
}

// SweepAssistantFiles drops files that were never sent, or that a turn kept for a chat
// that was going, and then everything on the disk that no row names, such as what a
// write that failed halfway left.
func (ctx *MahresourcesContext) SweepAssistantFiles() error {
	if err := ctx.db.Where("(chat_id = 0 AND created_at < ?) OR (chat_id <> 0 AND chat_id NOT IN (SELECT id FROM assistant_chats))",
		time.Now().Add(-assistantDraftAge)).Delete(&models.AssistantFile{}).Error; err != nil {
		return err
	}
	entries, err := afero.ReadDir(ctx.fs, assistantFileRoot)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// A file is written before its row, so a new one without a row is no orphan yet.
	before := time.Now().Add(-time.Hour)
	var rows []models.AssistantFile
	if err := ctx.db.Select("original", "prepared").Find(&rows).Error; err != nil {
		return err
	}
	kept := make(map[string]bool, 2*len(rows))
	for _, row := range rows {
		kept[row.Original], kept[row.Prepared] = true, true
	}
	var failed error
	for _, entry := range entries {
		location := path.Join(assistantFileRoot, entry.Name())
		if entry.IsDir() || kept[location] || entry.ModTime().After(before) {
			continue
		}
		if err := ctx.fs.Remove(location); err != nil && failed == nil {
			failed = fmt.Errorf("remove %s: %w", location, err)
		}
	}
	return failed
}
