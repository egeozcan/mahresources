package application_context

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"mahresources/contracts"
	"mahresources/models"
	"mahresources/plugin_system"
	"mahresources/plugingit"
)

// Installing and updating plugins from git. The design, and why each step is
// where it is, is in docs/architecture/plugin-git-sources.md.

const (
	pluginStagingDir  = ".mah-staging"
	pluginPreviousDir = ".mah-previous"
	// The first background check waits this long after boot, so a restart
	// loop does not turn into a fetch loop.
	pluginUpdateFirstCheck = 5 * time.Minute
)

// ErrPluginSourceNotFound is returned for a plugin that was not installed from
// git.
var ErrPluginSourceNotFound = errors.New("plugin was not installed from git")

// ErrNoPluginUpdate is returned when an update is requested and no newer
// version has been found.
var ErrNoPluginUpdate = errors.New("no update is available for this plugin")

// ErrPluginUpdateCandidateChanged is returned when an approval names a version
// other than the one that would be installed, so it cannot cover it.
var ErrPluginUpdateCandidateChanged = errors.New("the available update changed since it was reviewed; review it again")

// PluginUpdateConsentError is returned when an update asks for more than the
// operator consented to. Nothing has changed on disk when it is returned.
type PluginUpdateConsentError struct {
	Plugin    string
	Candidate string
	Version   string
	Delta     plugin_system.GrantDelta
	// NeedsPermissions is a widening other than commands; NeedsCommands is a
	// new or changed command, which keeps its own acknowledgement.
	NeedsPermissions bool
	NeedsCommands    bool
	Commands         []plugin_system.CommandDisplay
	// Approval identifies exactly what is asked for here; sending it back with
	// the confirmations approves this and nothing else.
	Approval string
}

func (e *PluginUpdateConsentError) Error() string {
	return fmt.Sprintf("the update of %s to %s asks for more than was consented to: %s",
		e.Plugin, e.Version, e.Delta.Describe())
}

// PluginUpdatePreview is what the manage page shows about an available update.
type PluginUpdatePreview struct {
	Commit           string
	Ref              string
	Version          string
	Delta            plugin_system.GrantDelta
	NeedsPermissions bool
	NeedsCommands    bool
	Commands         []plugin_system.CommandDisplay
	// Approval is the token to send back with the confirmations.
	Approval string
	// Error is set when the staged candidate cannot be read; the update can
	// still be retried, which fetches it again.
	Error string
}

// updateApproval identifies what an update asks for: the candidate, the
// widening against the consent on record, and the commands when they need
// acknowledging. An approval carrying it covers that and only that.
func updateApproval(commit string, delta plugin_system.GrantDelta, commands []plugin_system.CommandDisplay) string {
	return plugin_system.ApprovalFingerprint(struct {
		Commit   string
		Delta    plugin_system.GrantDelta
		Commands []plugin_system.CommandDisplay
	}{commit, delta, commands})
}

type pluginSourceService struct {
	root string
	git  *plugingit.Client
	// mu serializes every change to the plugin directory made here. These are
	// rare operator actions, so one lock is simpler than one per plugin and
	// costs nothing. Enable and disable do not take it; see busyMu.
	mu sync.Mutex
	// updates is the number of sources with a candidate, for the menu badge.
	updates atomic.Int64

	// busyMu guards the per-plugin markers that keep an update and an enable
	// or disable of the same plugin from overlapping. Either refuses while the
	// other is in flight; neither waits, so plugins are never serialized
	// against each other and concurrent enables keep the manager's semantics.
	busyMu       sync.Mutex
	stateChanges map[string]int
	// exclusive holds, for a plugin nothing else may change meanwhile, what
	// everybody else is told.
	exclusive map[string]error
	// checkSeq numbers the checks of each plugin as they start. Only the most
	// recently started check records its result: an older one finishing later
	// would replace a newer find with an older one.
	checkSeq map[string]uint64
}

func (s *pluginSourceService) beginCheck(name string) uint64 {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	if s.checkSeq == nil {
		s.checkSeq = map[string]uint64{}
	}
	s.checkSeq[name]++
	return s.checkSeq[name]
}

func (s *pluginSourceService) latestCheck(name string, seq uint64) bool {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	return s.checkSeq[name] == seq
}

// ErrPluginUpdateInProgress is returned by an enable or disable of a plugin
// that is being updated from git.
var ErrPluginUpdateInProgress = errors.New("an update of this plugin is in progress; try again when it finishes")

// ErrPluginStateChangeInProgress is returned by an update of a plugin that is
// being enabled or disabled.
var ErrPluginStateChangeInProgress = errors.New("an enable or disable of this plugin is in progress; try again when it finishes")

func (s *pluginSourceService) beginStateChange(name string) (func(), error) {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	if held := s.exclusive[name]; held != nil {
		return nil, held
	}
	if s.stateChanges == nil {
		s.stateChanges = map[string]int{}
	}
	s.stateChanges[name]++
	return func() {
		s.busyMu.Lock()
		defer s.busyMu.Unlock()
		if s.stateChanges[name]--; s.stateChanges[name] <= 0 {
			delete(s.stateChanges, name)
		}
	}, nil
}

func (s *pluginSourceService) beginUpdate(name string) (func(), error) {
	return s.beginExclusive(name, ErrPluginUpdateInProgress)
}

// beginDecision marks an enable that decides about optional capabilities.
func (s *pluginSourceService) beginDecision(name string) (func(), error) {
	return s.beginExclusive(name, ErrPluginStateChangeInProgress)
}

func (s *pluginSourceService) beginExclusive(name string, refusal error) (func(), error) {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	if held := s.exclusive[name]; held != nil {
		return nil, held
	}
	if s.stateChanges[name] > 0 {
		return nil, ErrPluginStateChangeInProgress
	}
	if s.exclusive == nil {
		s.exclusive = map[string]error{}
	}
	s.exclusive[name] = refusal
	return func() {
		s.busyMu.Lock()
		defer s.busyMu.Unlock()
		delete(s.exclusive, name)
	}, nil
}

func newPluginSourceService(root string, schemes []string, creds []plugingit.Credential) *pluginSourceService {
	if len(schemes) == 0 {
		schemes = []string{"https"}
	}
	return &pluginSourceService{root: root, git: plugingit.New(schemes).WithCredentials(creds)}
}

func (s *pluginSourceService) stagingRoot() string  { return filepath.Join(s.root, pluginStagingDir) }
func (s *pluginSourceService) previousRoot() string { return filepath.Join(s.root, pluginPreviousDir) }

func (s *pluginSourceService) candidateDir(name, commit string) string {
	return filepath.Join(s.stagingRoot(), "candidate-"+name+"-"+commit)
}

func (s *pluginSourceService) tempDir(prefix string) (string, error) {
	if err := os.MkdirAll(s.stagingRoot(), 0o755); err != nil {
		return "", fmt.Errorf("the plugin directory is not writable: %w", err)
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return filepath.Join(s.stagingRoot(), prefix+"-"+hex.EncodeToString(b[:])), nil
}

func (s *pluginSourceService) removalDir(name string) string {
	return filepath.Join(s.stagingRoot(), "removing-"+name)
}

// removeCandidates deletes superseded candidates of one plugin. The commit
// must be all that follows the name: a prefix match on "foo" would also take
// the candidates of "foo-bar".
func (s *pluginSourceService) removeCandidates(name, keepCommit string) {
	entries, _ := os.ReadDir(s.stagingRoot())
	prefix := "candidate-" + name + "-"
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		if ok && rest != keepCommit && plugingit.IsFullSHA(rest) {
			_ = os.RemoveAll(filepath.Join(s.stagingRoot(), e.Name()))
		}
	}
}

// A source row can outlive its files, and a plugin placed by hand can have
// the same name. Only a tree marked by the installer belongs to the row.
func pluginTreeMatches(dir, commit string) bool {
	if !plugingit.IsFullSHA(commit) {
		return false
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return false
	}
	path := filepath.Join(dir, plugingit.SourceMarker)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(commit)) {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && string(data) == commit
}

func (ctx *MahresourcesContext) installedPluginMatches(row *models.PluginSource) bool {
	if ctx.pluginManager == nil || ctx.pluginSources == nil {
		return false
	}
	dp := ctx.pluginManager.GetDiscoveredPlugin(row.PluginName)
	dir := filepath.Join(ctx.pluginSources.root, row.PluginName)
	return dp != nil && dp.Dir == dir && pluginTreeMatches(dir, row.InstalledCommit)
}

// recoverInterruptedPluginUpdates settles the plugin directory after an update
// that stopped part way, before discovery reads it:
//
//   - the plugin's directory is missing: the update stopped between its two
//     renames, so the previous version goes back;
//   - both are present and the live tree is the row's candidate: the swap
//     finished but was never recorded, so the row describes the backup. The
//     new tree goes back to staging and the backup back into place, so files
//     and record agree;
//   - the live tree is already the recorded install: the update was recorded.
//     The backup is kept: the new version may not have started before the
//     crash, and the next update replaces the backup anyway.
//
// db may be nil or not yet migrated (this runs before the migrations on a
// first boot). Without a matching row the directories are left as they are.
func recoverInterruptedPluginUpdates(db *gorm.DB, root string) {
	previous := filepath.Join(root, pluginPreviousDir)
	entries, err := os.ReadDir(previous)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		live := filepath.Join(root, e.Name())
		backup := filepath.Join(previous, e.Name())
		var row models.PluginSource
		if db == nil || db.Where("plugin_name = ?", e.Name()).First(&row).Error != nil ||
			!pluginTreeMatches(backup, row.InstalledCommit) {
			continue
		}
		if _, err := os.Lstat(live); !os.IsNotExist(err) {
			// A later check can offer another candidate while the backup
			// from a recorded update is still here. Match both trees.
			if !pluginTreeMatches(live, row.CandidateCommit) {
				continue
			}
			unrecorded := filepath.Join(root, pluginStagingDir, "candidate-"+e.Name()+"-"+row.CandidateCommit)
			_ = os.MkdirAll(filepath.Dir(unrecorded), 0o755)
			_ = os.RemoveAll(unrecorded)
			if err := os.Rename(live, unrecorded); err != nil {
				log.Printf("[plugin] warning: could not undo the unrecorded update of %s: %v", e.Name(), err)
				continue
			}
		}
		if err := os.Rename(backup, live); err != nil {
			log.Printf("[plugin] warning: could not restore %s after an interrupted update: %v", e.Name(), err)
			continue
		}
		log.Printf("[plugin] restored the previous version of %s after an interrupted update", e.Name())
	}
}

// PluginGitStatus reports whether plugins can be installed from git here, and
// the schemes that are allowed.
func (ctx *MahresourcesContext) PluginGitStatus() (available bool, schemes []string, reason string) {
	if ctx.pluginManager == nil || ctx.pluginSources == nil {
		return false, nil, "plugins are disabled"
	}
	if err := ctx.pluginSources.git.Available(); err != nil {
		return false, ctx.pluginSources.git.Schemes(), err.Error()
	}
	return true, ctx.pluginSources.git.Schemes(), ""
}

// PluginUpdateCount is the number of git-installed plugins with an update
// available, as of the last check.
func (ctx *MahresourcesContext) PluginUpdateCount() int {
	if ctx.pluginSources == nil {
		return 0
	}
	return int(ctx.pluginSources.updates.Load())
}

func (ctx *MahresourcesContext) refreshPluginUpdateCount() {
	sources, err := ctx.installedPluginSources("")
	if err != nil {
		return
	}
	var n int64
	for _, row := range sources {
		if row.CandidateCommit != "" {
			n++
		}
	}
	ctx.pluginSources.updates.Store(n)
}

func (ctx *MahresourcesContext) installedPluginSources(name string) ([]models.PluginSource, error) {
	var rows []models.PluginSource
	q := ctx.db.Order("plugin_name")
	if name != "" {
		q = q.Where("plugin_name = ?", name)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	installed := rows[:0]
	for i := range rows {
		if ctx.installedPluginMatches(&rows[i]) {
			installed = append(installed, rows[i])
		}
	}
	return installed, nil
}

// PluginSources returns the installed git sources, keyed by plugin name.
func (ctx *MahresourcesContext) PluginSources() (map[string]models.PluginSource, error) {
	rows, err := ctx.installedPluginSources("")
	if err != nil {
		return nil, err
	}
	out := make(map[string]models.PluginSource, len(rows))
	for _, r := range rows {
		out[r.PluginName] = r
	}
	return out, nil
}

func (ctx *MahresourcesContext) pluginSource(name string) (*models.PluginSource, error) {
	var row models.PluginSource
	if err := ctx.db.Where("plugin_name = ?", name).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: %q", ErrPluginSourceNotFound, name)
		}
		return nil, err
	}
	return &row, nil
}

func (ctx *MahresourcesContext) pluginSourcesReady() (*pluginSourceService, error) {
	if ctx.pluginManager == nil || ctx.pluginSources == nil {
		return nil, fmt.Errorf("plugin manager not initialized")
	}
	if err := ctx.pluginSources.git.Available(); err != nil {
		return nil, err
	}
	return ctx.pluginSources, nil
}

// stage fetches target into a new directory under the staging root and
// validates the plugin tree in it. It returns the plugin directory (the
// subdirectory when one is set), the fetched commit and the plugin's header.
// The caller owns the returned holder directory.
func (ctx *MahresourcesContext) stagePluginTree(reqCtx context.Context, svc *pluginSourceService, repoURL, subdir string, target plugingit.Target) (holder, pluginDir, commit string, dp plugin_system.DiscoveredPlugin, err error) {
	holder, err = svc.tempDir("fetch")
	if err != nil {
		return "", "", "", dp, err
	}
	fail := func(e error) (string, string, string, plugin_system.DiscoveredPlugin, error) {
		_ = os.RemoveAll(holder)
		return "", "", "", plugin_system.DiscoveredPlugin{}, e
	}
	if err := os.MkdirAll(holder, 0o755); err != nil {
		return fail(err)
	}
	tree := filepath.Join(holder, "tree")
	commit, err = svc.git.Fetch(reqCtx, repoURL, target, tree)
	if err != nil {
		return fail(err)
	}
	// Every component is checked, not only the last: Lstat follows a symlink
	// in an earlier one, which could point the plugin folder anywhere on disk.
	pluginDir = tree
	if subdir != "" {
		for _, part := range strings.Split(subdir, "/") {
			pluginDir = filepath.Join(pluginDir, part)
			if info, statErr := os.Lstat(pluginDir); statErr != nil || !info.IsDir() {
				return fail(fmt.Errorf("the repository has no directory %q", subdir))
			}
		}
	}
	if err := plugingit.ValidateTree(pluginDir); err != nil {
		return fail(err)
	}
	if _, statErr := os.Stat(filepath.Join(pluginDir, "plugin.lua")); statErr != nil {
		where := "its root"
		if subdir != "" {
			where = subdir
		}
		return fail(fmt.Errorf("the repository has no plugin.lua at %s", where))
	}
	dp, err = ctx.pluginManager.InspectPluginDir(pluginDir)
	if err != nil {
		return fail(fmt.Errorf("the plugin cannot be read: %w", err))
	}
	marker := filepath.Join(pluginDir, plugingit.SourceMarker)
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		return fail(fmt.Errorf("%s is reserved for the plugin installer", plugingit.SourceMarker))
	}
	if err := os.WriteFile(marker, []byte(commit), 0o644); err != nil {
		return fail(fmt.Errorf("recording the plugin commit: %w", err))
	}
	return holder, pluginDir, commit, dp, nil
}

// InstallPluginFromGit fetches a plugin and adds it, disabled. Enabling it is a
// separate step, and remains the consent gesture it always was.
func (ctx *MahresourcesContext) InstallPluginFromGit(reqCtx context.Context, repoURL, ref, subdir string) (*models.PluginSource, error) {
	svc, err := ctx.pluginSourcesReady()
	if err != nil {
		return nil, err
	}
	repoURL = strings.TrimSpace(repoURL)
	ref = strings.TrimSpace(ref)
	if err := svc.git.ValidateURL(repoURL); err != nil {
		return nil, err
	}
	if err := plugingit.ValidateRef(ref); err != nil {
		return nil, err
	}
	subdir, err = plugingit.CleanSubdir(subdir)
	if err != nil {
		return nil, err
	}

	refs, err := svc.git.LsRemote(reqCtx, repoURL)
	if err != nil {
		return nil, err
	}
	target, err := plugingit.ResolveInstall(refs, ref)
	if err != nil {
		return nil, err
	}
	holder, pluginDir, commit, dp, err := ctx.stagePluginTree(reqCtx, svc, repoURL, subdir, target)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(holder)

	svc.mu.Lock()
	defer svc.mu.Unlock()

	if ctx.pluginManager.GetDiscoveredPlugin(dp.Name) != nil {
		return nil, fmt.Errorf("%w: %q", plugin_system.ErrPluginNameTaken, dp.Name)
	}
	final := filepath.Join(svc.root, dp.Name)
	if _, err := os.Lstat(final); !os.IsNotExist(err) {
		return nil, fmt.Errorf("the plugin directory already has an entry named %q", dp.Name)
	}
	// A row with neither files nor a discovered plugin is what an install that
	// stopped after recording itself leaves; this install replaces it.
	var existing models.PluginSource
	switch err := ctx.db.Where("plugin_name = ?", dp.Name).First(&existing).Error; {
	case err == nil:
		if err := os.RemoveAll(svc.removalDir(dp.Name)); err != nil {
			return nil, fmt.Errorf("finishing the previous uninstall: %w", err)
		}
		if err := ctx.db.Delete(&models.PluginSource{}, existing.ID).Error; err != nil {
			return nil, err
		}
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return nil, err
	}

	// A state row can outlive its plugin (removed by hand without a purge).
	// Left enabled, it would start this install at the next boot without the
	// enable that is the consent step. Cleared before the files are in place,
	// so a crash in between cannot leave the new plugin enabled.
	if err := ctx.db.Model(&models.PluginState{}).Where("plugin_name = ?", dp.Name).Update("enabled", false).Error; err != nil {
		return nil, fmt.Errorf("recording the plugin: %w", err)
	}
	// Recorded before the files move: a crash after this leaves either a row
	// with no files, which the next install of the name replaces, or the
	// plugin on disk with its row, which the next boot discovers as installed
	// from git. The other order could leave files with no row, which neither
	// install (name taken) nor uninstall (not from git) would touch.
	row := models.PluginSource{
		PluginName:       dp.Name,
		RepoURL:          repoURL,
		Ref:              target.Ref,
		TrackKind:        target.Kind,
		Subdir:           subdir,
		InstalledCommit:  commit,
		InstalledVersion: dp.Version,
		InstalledAt:      time.Now(),
	}
	if err := ctx.db.Create(&row).Error; err != nil {
		return nil, fmt.Errorf("recording the plugin: %w", err)
	}
	undo := func(cause error) (*models.PluginSource, error) {
		// An enable can have started the plugin in the meantime; then its
		// files and record stay, and only the error is reported.
		if err := ctx.pluginManager.RemoveDiscoveredPlugin(dp.Name); err != nil && ctx.pluginManager.GetDiscoveredPlugin(dp.Name) != nil {
			return nil, cause
		}
		_ = os.RemoveAll(final)
		_ = ctx.db.Delete(&models.PluginSource{}, row.ID).Error
		return nil, cause
	}
	if err := os.Rename(pluginDir, final); err != nil {
		_ = ctx.db.Delete(&models.PluginSource{}, row.ID).Error
		return nil, fmt.Errorf("moving the plugin into place: %w", err)
	}
	installed, err := ctx.pluginManager.InspectPluginDir(final)
	if err == nil && installed.Name != dp.Name {
		err = fmt.Errorf("the plugin changed its name while being installed")
	}
	if err == nil {
		err = ctx.pluginManager.AddDiscoveredPlugin(installed)
	}
	if err != nil {
		return undo(err)
	}
	if _, err := ctx.EnsurePluginStates(); err != nil {
		return undo(fmt.Errorf("recording the plugin: %w", err))
	}
	ctx.Logger().Info("system", "plugin", nil, dp.Name, "plugin installed from git", map[string]interface{}{
		"url": repoURL, "ref": target.Ref, "commit": commit, "version": dp.Version,
	})
	return &row, nil
}

// CheckPluginUpdates looks for a newer version of one plugin, or of every
// git-installed plugin when name is empty. A newer version is fetched and
// staged so its permissions can be shown before it is applied. Errors are
// recorded on each source; the returned error is only for the whole run.
func (ctx *MahresourcesContext) CheckPluginUpdates(reqCtx context.Context, name string) ([]models.PluginSource, error) {
	svc, err := ctx.pluginSourcesReady()
	if err != nil {
		return nil, err
	}
	rows, err := ctx.installedPluginSources(name)
	if err != nil {
		return nil, err
	}
	if name != "" && len(rows) == 0 {
		return nil, fmt.Errorf("%w: %q", ErrPluginSourceNotFound, name)
	}
	for i := range rows {
		if err = ctx.checkOnePluginSource(reqCtx, svc, &rows[i]); err != nil {
			break
		}
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	ctx.refreshPluginUpdateCount()
	if err != nil {
		return nil, err
	}
	// A slower check can be superseded while fetching. Report what the
	// operator can actually apply, including the result of a newer check.
	return ctx.installedPluginSources(name)
}

func (ctx *MahresourcesContext) checkOnePluginSource(reqCtx context.Context, svc *pluginSourceService, row *models.PluginSource) error {
	now := time.Now()
	seq := svc.beginCheck(row.PluginName)
	installedAtStart := row.InstalledCommit
	candidate := plugingit.Target{}
	var candidateVersion, candidateGrants, stagedDir, holder string
	keep := false

	err := func() error {
		refs, err := svc.git.LsRemote(reqCtx, row.RepoURL)
		if err != nil {
			return err
		}
		target, newer, err := plugingit.Latest(refs, row.TrackKind, row.Ref, row.InstalledCommit)
		if err != nil || !newer {
			return err
		}
		if staged := svc.candidateDir(row.PluginName, row.CandidateCommit); target.Commit == row.CandidateCommit && pluginTreeMatches(staged, row.CandidateCommit) {
			// What it declares is read again: a release that did not know a
			// manifest key fingerprinted the candidate without it, and this one
			// would refuse the update for declaring something else.
			dp, err := ctx.pluginManager.InspectPluginDir(staged)
			if err != nil {
				return err
			}
			keep = true
			candidate = target
			candidateGrants = plugin_system.GrantsFingerprint(plugin_system.GrantsFromManifest(dp.Manifest))
			return nil
		}
		var pluginDir, commit string
		var dp plugin_system.DiscoveredPlugin
		holder, pluginDir, commit, dp, err = ctx.stagePluginTree(reqCtx, svc, row.RepoURL, row.Subdir, target)
		if err != nil {
			return err
		}
		if dp.Name != row.PluginName {
			return fmt.Errorf("the newer version calls itself %q, not %q, so it is a different plugin and is not offered as an update", dp.Name, row.PluginName)
		}
		if commit == row.InstalledCommit {
			// The branch moved back between the listing and the fetch.
			return nil
		}
		candidate = plugingit.Target{Kind: target.Kind, Ref: target.Ref, Commit: commit}
		candidateVersion = dp.Version
		candidateGrants = plugin_system.GrantsFingerprint(plugin_system.GrantsFromManifest(dp.Manifest))
		stagedDir = pluginDir
		return nil
	}()
	if holder != "" {
		defer os.RemoveAll(holder)
	}

	if pluginCheckTestHook != nil {
		pluginCheckTestHook()
	}
	// Recorded under the lock, and only if no update was applied and no check
	// started after this one: either would make this result stale, offering
	// the installed version or an older candidate.
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if !svc.latestCheck(row.PluginName, seq) {
		return nil
	}
	var current models.PluginSource
	if dbErr := ctx.db.Where("id = ?", row.ID).First(&current).Error; dbErr != nil {
		if errors.Is(dbErr, gorm.ErrRecordNotFound) {
			return nil // uninstalled while the check was running
		}
		return dbErr
	}
	if current.InstalledCommit != installedAtStart {
		return nil
	}
	*row = current
	row.LastCheckedAt = &now
	row.LastError = ""
	switch {
	case err != nil:
		row.LastError = err.Error()
	case keep:
		if row.CandidateCommit != candidate.Commit {
			return nil
		}
		row.CandidateRef = candidate.Ref
		row.CandidateGrants = candidateGrants
	case candidate.Commit != "":
		dest := svc.candidateDir(row.PluginName, candidate.Commit)
		if err := os.RemoveAll(dest); err != nil {
			row.LastError = err.Error()
			break
		}
		if renameErr := os.Rename(stagedDir, dest); renameErr != nil {
			row.LastError = renameErr.Error()
			break
		}
		row.CandidateCommit, row.CandidateRef, row.CandidateVersion = candidate.Commit, candidate.Ref, candidateVersion
		row.CandidateGrants = candidateGrants
	default:
		row.CandidateCommit, row.CandidateRef, row.CandidateVersion, row.CandidateGrants = "", "", "", ""
	}
	if dbErr := ctx.db.Model(&models.PluginSource{}).Where("id = ?", row.ID).Updates(map[string]interface{}{
		"last_checked_at":   row.LastCheckedAt,
		"last_error":        row.LastError,
		"candidate_commit":  row.CandidateCommit,
		"candidate_ref":     row.CandidateRef,
		"candidate_version": row.CandidateVersion,
		"candidate_grants":  row.CandidateGrants,
	}).Error; dbErr != nil {
		svc.removeCandidates(row.PluginName, current.CandidateCommit)
		return fmt.Errorf("recording the update check of %s: %w", row.PluginName, dbErr)
	}
	// Never discard the previous candidate until its replacement is durable.
	svc.removeCandidates(row.PluginName, row.CandidateCommit)
	return nil
}

// stagedCandidate returns the staged tree of a source's candidate, fetching it
// again when the staged copy is gone.
func (ctx *MahresourcesContext) stagedCandidate(reqCtx context.Context, svc *pluginSourceService, row *models.PluginSource) (string, plugin_system.DiscoveredPlugin, error) {
	dir := svc.candidateDir(row.PluginName, row.CandidateCommit)
	if !pluginTreeMatches(dir, row.CandidateCommit) {
		target := plugingit.Target{Kind: plugingit.TrackCommit, Ref: row.CandidateCommit, Commit: row.CandidateCommit}
		holder, pluginDir, _, _, err := ctx.stagePluginTree(reqCtx, svc, row.RepoURL, row.Subdir, target)
		if err != nil {
			return "", plugin_system.DiscoveredPlugin{}, err
		}
		defer os.RemoveAll(holder)
		if err := os.RemoveAll(dir); err != nil {
			return "", plugin_system.DiscoveredPlugin{}, err
		}
		if err := os.Rename(pluginDir, dir); err != nil {
			return "", plugin_system.DiscoveredPlugin{}, err
		}
	}
	// Read again every time: the staged tree is on disk, and what is applied is
	// what is checked.
	if err := plugingit.ValidateTree(dir); err != nil {
		return "", plugin_system.DiscoveredPlugin{}, err
	}
	dp, err := ctx.pluginManager.InspectPluginDir(dir)
	if err != nil {
		return "", plugin_system.DiscoveredPlugin{}, err
	}
	if dp.Name != row.PluginName {
		return "", plugin_system.DiscoveredPlugin{}, fmt.Errorf("the staged version calls itself %q, not %q", dp.Name, row.PluginName)
	}
	if err := candidateDeclaresWhatWasChecked(row, dp); err != nil {
		return "", plugin_system.DiscoveredPlugin{}, err
	}
	return dir, dp, nil
}

// errCandidateUnstable is returned for a candidate that declares other grants
// than when the check staged it. plugin.lua runs to declare itself, so it can
// vary its answer; what is approved must be what is applied.
var errCandidateUnstable = errors.New("the new version declares different permissions than when it was checked, so what it asks for cannot be reviewed; it is not applied")

func candidateDeclaresWhatWasChecked(row *models.PluginSource, dp plugin_system.DiscoveredPlugin) error {
	if plugin_system.GrantsFingerprint(plugin_system.GrantsFromManifest(dp.Manifest)) != row.CandidateGrants {
		return errCandidateUnstable
	}
	return nil
}

// pluginUpdateDelta compares a candidate against what the operator consented
// to. A plugin with no record was grandfathered with what it declares now, so
// the current manifest stands in for the record.
func (ctx *MahresourcesContext) pluginUpdateDelta(name string, candidate plugin_system.Manifest) (plugin_system.GrantDelta, error) {
	consented, present, err := (&pluginConsentStore{ctx: ctx}).ConsentFor(name)
	if err != nil {
		return plugin_system.GrantDelta{}, err
	}
	if !present {
		current := ctx.pluginManager.GetDiscoveredPlugin(name)
		if current == nil {
			return plugin_system.GrantDelta{}, fmt.Errorf("plugin %q not found", name)
		}
		consented = plugin_system.GrantsFromManifest(current.Manifest)
	}
	return plugin_system.CompareGrants(consented, candidate), nil
}

func splitDelta(d plugin_system.GrantDelta) (permissions, commands bool) {
	commands = len(d.ChangedCommands) > 0
	rest := d
	rest.ChangedCommands = nil
	return !rest.Empty(), commands
}

// PluginUpdatePreview reads the staged candidate of a plugin and compares it
// with the stored consent. It returns nil when no update is available. The
// comparison is made whether or not the plugin is enabled: a disabled plugin
// is updated without a prompt, and the page says what enabling will grant.
func (ctx *MahresourcesContext) PluginUpdatePreview(name string) *PluginUpdatePreview {
	if ctx.pluginSources == nil || ctx.pluginManager == nil {
		return nil
	}
	row, err := ctx.pluginSource(name)
	if err != nil || row.CandidateCommit == "" {
		return nil
	}
	preview := &PluginUpdatePreview{Commit: row.CandidateCommit, Ref: row.CandidateRef, Version: row.CandidateVersion}
	dir := ctx.pluginSources.candidateDir(name, row.CandidateCommit)
	if !pluginTreeMatches(dir, row.CandidateCommit) {
		preview.Error = "the new version is no longer staged; updating fetches it again"
		return preview
	}
	dp, err := ctx.pluginManager.InspectPluginDir(dir)
	if err != nil {
		preview.Error = err.Error()
		return preview
	}
	if err := candidateDeclaresWhatWasChecked(row, dp); err != nil {
		preview.Error = err.Error()
		return preview
	}
	delta, err := ctx.pluginUpdateDelta(name, dp.Manifest)
	if err != nil {
		preview.Error = err.Error()
		return preview
	}
	preview.Delta = delta
	preview.NeedsPermissions, preview.NeedsCommands = splitDelta(delta)
	if preview.NeedsCommands {
		preview.Commands = plugin_system.CommandDisplays(dp.Manifest)
	}
	preview.Approval = updateApproval(row.CandidateCommit, delta, preview.Commands)
	return preview
}

// UpdatePlugin applies the available update of a git-installed plugin.
//
// A disabled plugin only has its files replaced. An enabled one is reloaded
// on the new version, which records consent for what that version declares;
// an update asking for more than the operator consented to is refused with a
// PluginUpdateConsentError until opts approves it. If the new version fails to
// load, the old files, consent and running version are restored.
func (ctx *MahresourcesContext) UpdatePlugin(reqCtx context.Context, name string, opts contracts.PluginUpdateOptions) (*contracts.PluginUpdateResult, error) {
	svc, err := ctx.pluginSourcesReady()
	if err != nil {
		return nil, err
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()

	row, err := ctx.pluginSource(name)
	if err != nil {
		return nil, err
	}
	if row.CandidateCommit == "" {
		return nil, fmt.Errorf("%w: %q", ErrNoPluginUpdate, name)
	}
	// An approval is of one version. Without the commit it was given for, it
	// could carry over to whatever the next check staged.
	if (opts.Commit != "" || opts.ConfirmPermissions || opts.ConfirmCommands) && opts.Commit != row.CandidateCommit {
		return nil, ErrPluginUpdateCandidateChanged
	}
	done, err := svc.beginUpdate(name)
	if err != nil {
		return nil, fmt.Errorf("plugin %q: %w", name, err)
	}
	defer done()
	// An enable started some other way (boot reconciliation) is visible only
	// to the manager.
	if ctx.pluginManager.EnableInFlight(name) {
		return nil, fmt.Errorf("plugin %q: %w", name, ErrPluginStateChangeInProgress)
	}
	current := ctx.pluginManager.GetDiscoveredPlugin(name)
	if current == nil {
		return nil, fmt.Errorf("plugin %q not found", name)
	}
	oldDP := *current
	live := filepath.Join(svc.root, name)
	backup := filepath.Join(svc.previousRoot(), name)
	if oldDP.Dir != live {
		return nil, fmt.Errorf("%w: %q", ErrPluginSourceNotFound, name)
	}
	if _, err := os.Lstat(live); os.IsNotExist(err) && pluginTreeMatches(backup, row.InstalledCommit) {
		if err := os.Rename(backup, live); err != nil {
			return nil, fmt.Errorf("restoring the installed version of %q: %w", name, err)
		}
	}
	if !pluginTreeMatches(live, row.InstalledCommit) {
		return nil, fmt.Errorf("%w: %q", ErrPluginSourceNotFound, name)
	}

	candDir, candDP, err := ctx.stagedCandidate(reqCtx, svc, row)
	if err != nil {
		return nil, err
	}

	state, err := ctx.GetPluginState(name)
	if err != nil {
		return nil, err
	}
	wantEnabled := state.Enabled || ctx.pluginManager.IsEnabled(name)
	running := ctx.pluginManager.IsEnabled(name)
	if pluginUpdateTestHook != nil {
		pluginUpdateTestHook("state-read")
	}

	confirmCommands := opts.ConfirmCommands
	if wantEnabled {
		delta, err := ctx.pluginUpdateDelta(name, candDP.Manifest)
		if err != nil {
			return nil, err
		}
		needsPermissions, needsCommands := splitDelta(delta)
		var commands []plugin_system.CommandDisplay
		if needsCommands {
			commands = plugin_system.CommandDisplays(candDP.Manifest)
		}
		approval := updateApproval(row.CandidateCommit, delta, commands)
		if (needsPermissions && !opts.ConfirmPermissions) || (needsCommands && !opts.ConfirmCommands) {
			return nil, &PluginUpdateConsentError{
				Plugin: name, Candidate: row.CandidateCommit, Version: candDP.Version, Delta: delta,
				NeedsPermissions: needsPermissions, NeedsCommands: needsCommands,
				Commands: commands, Approval: approval,
			}
		}
		if (needsPermissions || needsCommands) && opts.Approval != approval {
			return nil, ErrPluginUpdateCandidateChanged
		}
		// Unchanged commands were acknowledged before; CompareGrants reports
		// every command as changed when they were not.
		if !needsCommands {
			confirmCommands = true
		}
	}

	// The new version's required settings may not be filled in yet. It is still
	// installed, but left disabled: settings are declared by the version that is
	// installed, so the operator can only fill them in after this.
	var warning string
	if wantEnabled {
		// The stored values with the new version's defaults only: a required
		// setting it adds with a default is not missing, and one the old version
		// defaulted but the new one does not is.
		settings := map[string]any{}
		if state.SettingsJSON != "" {
			_ = json.Unmarshal([]byte(state.SettingsJSON), &settings)
		}
		settings = plugin_system.ApplyDefaults(candDP.Settings, settings)
		if missing := plugin_system.CheckRequiredSettings(candDP.Settings, settings); len(missing) > 0 {
			warning = fmt.Sprintf("the new version needs settings that are not filled in (%s); it was installed and left disabled", strings.Join(missing, ", "))
			wantEnabled = false
		}
	}

	previousGrants := state.GrantsJSON
	if err := os.MkdirAll(svc.previousRoot(), 0o755); err != nil {
		return nil, err
	}
	if err := os.RemoveAll(backup); err != nil {
		return nil, fmt.Errorf("removing the previous backup: %w", err)
	}

	// The old generation stops before its files move, so nothing it does in
	// its last moments reads the new tree.
	if running {
		// An error after the VM is gone (a quarantined command runtime) has
		// been logged by the disable and does not stop the update; only a
		// version still running does.
		// If missing settings will leave the plugin disabled, its dependents
		// need the same protection as on an ordinary disable.
		if err := ctx.setPluginEnabled(name, false, PluginEnableOptions{forReload: wantEnabled}); err != nil && ctx.pluginManager.IsEnabled(name) {
			return nil, fmt.Errorf("stopping the running version: %w", err)
		}
	}
	restart := func() error {
		if !running {
			return nil
		}
		err := ctx.restartPlugin(name, previousGrants)
		if err != nil {
			ctx.Logger().Error("system", "plugin", nil, name, "could not restart the previous version after a failed update", map[string]interface{}{"error": err.Error()})
		}
		return err
	}
	// restartFailed adds a failed restart to the error the caller returns: the
	// previous version is back on disk but not running.
	restartFailed := func(cause error, restartErr error) error {
		if restartErr == nil {
			return cause
		}
		return fmt.Errorf("%w; the previous version is restored but could not be started again: %v", cause, restartErr)
	}

	if err := os.Rename(live, backup); err != nil {
		return nil, restartFailed(fmt.Errorf("moving the installed version aside: %w", err), restart())
	}
	if err := os.Rename(candDir, live); err != nil {
		_ = os.Rename(backup, live)
		return nil, restartFailed(fmt.Errorf("moving the new version into place: %w", err), restart())
	}
	newDP, err := ctx.pluginManager.InspectPluginDir(live)
	if err == nil && newDP.Name != name {
		err = fmt.Errorf("the new version calls itself %q", newDP.Name)
	}
	// plugin.lua runs to declare itself, and can tell where it runs from (its
	// path is the chunk name error() reports). What was reviewed in staging
	// must be exactly what it declares in place, or the approval was of
	// something else.
	if err == nil && !reflect.DeepEqual(plugin_system.GrantsFromManifest(newDP.Manifest), plugin_system.GrantsFromManifest(candDP.Manifest)) {
		err = fmt.Errorf("the new version declares different permissions in place than it did when it was reviewed")
	}
	if err == nil {
		err = ctx.pluginManager.ReplaceDiscoveredPlugin(newDP)
	}

	// The record is restored first, while both trees are still on disk: a crash
	// after it leaves the backup beside the new tree with the candidate still
	// offered, which boot recovery reads as an unrecorded swap and undoes.
	restoreRow := func() error {
		err := ctx.db.Model(&models.PluginSource{}).Where("id = ?", row.ID).Updates(map[string]interface{}{
			"installed_commit":  row.InstalledCommit,
			"installed_version": row.InstalledVersion,
			"installed_at":      row.InstalledAt,
			"ref":               row.Ref,
			"candidate_commit":  row.CandidateCommit,
			"candidate_ref":     row.CandidateRef,
			"candidate_version": row.CandidateVersion,
			"candidate_grants":  row.CandidateGrants,
		}).Error
		if err != nil {
			ctx.Logger().Error("system", "plugin", nil, name, "could not restore the git source record after a failed update", map[string]interface{}{"error": err.Error()})
		}
		return err
	}
	rollback := func(cause error) error {
		if ctx.pluginManager.IsEnabled(name) {
			_ = ctx.setPluginEnabled(name, false, PluginEnableOptions{forReload: true})
		}
		rowErr := restoreRow()
		ctx.restoreGrants(name, previousGrants)
		// The failed version goes back to staging, so it stays reviewable and
		// can be retried: a failed load is often fixed by a setting.
		_ = os.RemoveAll(candDir)
		_ = os.Rename(live, candDir)
		if renameErr := os.Rename(backup, live); renameErr != nil {
			ctx.Logger().Error("system", "plugin", nil, name, "could not restore the previous version after a failed update", map[string]interface{}{"error": renameErr.Error()})
			return fmt.Errorf("the update failed (%v) and the previous version could not be restored: %w", cause, renameErr)
		}
		_ = ctx.pluginManager.ReplaceDiscoveredPlugin(oldDP)
		ctx.restoreGrants(name, previousGrants)
		restartErr := restart()
		ctx.Logger().Warning("system", "plugin", nil, name, "plugin update failed and was rolled back", map[string]interface{}{
			"error": cause.Error(), "version": candDP.Version, "commit": row.CandidateCommit,
		})
		result := restartFailed(fmt.Errorf("the update to %s failed and was rolled back: %w", candDP.Version, cause), restartErr)
		if rowErr != nil {
			result = fmt.Errorf("%w; the git source record could not be restored and may describe the failed version: %v", result, rowErr)
		}
		return result
	}
	// Recorded before the new version starts. A crash from here on leaves the
	// record describing the files on disk, and the consent still the previous
	// version's until the enable below records the new one. Recorded after
	// it, a crash could leave the new version running under a record that
	// describes the old, and boot recovery would put the old files back under
	// the new consent.
	if err == nil {
		err = ctx.db.Model(&models.PluginSource{}).Where("id = ?", row.ID).Updates(map[string]interface{}{
			"installed_commit":  row.CandidateCommit,
			"installed_version": newDP.Version,
			"installed_at":      time.Now(),
			"ref":               row.CandidateRef,
			"candidate_commit":  "",
			"candidate_ref":     "",
			"candidate_version": "",
			"candidate_grants":  "",
		}).Error
		if err != nil {
			err = fmt.Errorf("recording the update: %w", err)
		}
	}
	if err != nil {
		return nil, rollback(err)
	}

	if pluginUpdateTestHook != nil {
		pluginUpdateTestHook("enabling")
	}
	if wantEnabled {
		if err := ctx.setPluginEnabled(name, true, PluginEnableOptions{ConfirmCommands: confirmCommands, keepOptional: true}); err != nil {
			return nil, rollback(err)
		}
	} else if state.Enabled {
		// Left disabled for missing settings: settle the row to match.
		_ = ctx.setPluginEnabled(name, false, PluginEnableOptions{forReload: true})
	}

	_ = os.RemoveAll(backup)
	svc.removeCandidates(name, "")
	ctx.refreshPluginUpdateCount()
	ctx.Logger().Info("system", "plugin", nil, name, "plugin updated from git", map[string]interface{}{
		"from": oldDP.Version, "to": newDP.Version, "commit": row.CandidateCommit,
	})
	return &contracts.PluginUpdateResult{
		Plugin: name, Version: newDP.Version, Commit: row.CandidateCommit,
		Enabled: ctx.pluginManager.IsEnabled(name), Warning: warning, Previous: oldDP.Version,
	}, nil
}

// restoreGrants writes a consent record back verbatim, including an empty one.
func (ctx *MahresourcesContext) restoreGrants(name, grants string) {
	if err := ctx.db.Model(&models.PluginState{}).Where("plugin_name = ?", name).
		Update("grants_json", grants).Error; err != nil {
		ctx.Logger().Error("system", "plugin", nil, name, "could not restore the consent record after a failed update", map[string]interface{}{"error": err.Error()})
	}
}

// UninstallPlugin removes a disabled git-installed plugin's files and source
// record. purge also deletes its settings, consent and stored data; without it
// they stay, and a reinstall under the same name finds them.
func (ctx *MahresourcesContext) UninstallPlugin(name string, purge bool) error {
	if ctx.pluginManager == nil || ctx.pluginSources == nil {
		return fmt.Errorf("plugin manager not initialized")
	}
	svc := ctx.pluginSources
	svc.mu.Lock()
	defer svc.mu.Unlock()

	row, err := ctx.pluginSource(name)
	if err != nil {
		return err
	}
	// The same marker as an update: an enable cannot start between the checks
	// below and the files being removed.
	done, err := svc.beginUpdate(name)
	if err != nil {
		return fmt.Errorf("plugin %q: %w", name, err)
	}
	defer done()
	if ctx.pluginManager.EnableInFlight(name) || ctx.pluginManager.IsEnabled(name) {
		return fmt.Errorf("%w: disable %q first", plugin_system.ErrPluginStillEnabled, name)
	}
	if state, err := ctx.GetPluginState(name); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	} else if err == nil && state.Enabled {
		return fmt.Errorf("%w: disable %q first", plugin_system.ErrPluginStillEnabled, name)
	}
	dir := filepath.Join(svc.root, name)
	dp := ctx.pluginManager.GetDiscoveredPlugin(name)
	// A retry after a failed purge may already have removed the files.
	_, statErr := os.Lstat(dir)
	if (dp != nil && dp.Dir != dir) || (!os.IsNotExist(statErr) && !pluginTreeMatches(dir, row.InstalledCommit)) {
		return fmt.Errorf("%w: %q", ErrPluginSourceNotFound, name)
	}
	// A partial recursive removal can delete the commit marker first. Move
	// the entire owned tree aside so retries never have to guess who owns
	// the remaining files or remove an unrelated replacement.
	removing := svc.removalDir(name)
	if statErr == nil {
		if err := os.MkdirAll(svc.stagingRoot(), 0o755); err != nil {
			return err
		}
		if err := os.Rename(dir, removing); err != nil {
			return fmt.Errorf("moving the plugin aside for removal: %w", err)
		}
	}
	if dp != nil {
		if err := ctx.pluginManager.RemoveDiscoveredPlugin(name); err != nil {
			if statErr == nil {
				if restoreErr := os.Rename(removing, dir); restoreErr != nil {
					return fmt.Errorf("%w; restoring the plugin: %v", err, restoreErr)
				}
			}
			return err
		}
	}
	// The plugin has left discovery even if cleanup has to be retried.
	defer ctx.refreshPluginUpdateCount()
	if err := os.RemoveAll(removing); err != nil {
		return fmt.Errorf("removing the plugin's files: %w", err)
	}
	svc.removeCandidates(name, "")
	// A backup left by an interrupted update would otherwise be put back by
	// boot recovery, bringing the plugin back as one placed by hand.
	if err := os.RemoveAll(filepath.Join(svc.previousRoot(), name)); err != nil {
		return fmt.Errorf("removing the plugin's backup: %w", err)
	}
	// The purge comes before the source row goes: a failed purge leaves the
	// row, so a retry still finds a git-installed plugin to finish.
	if purge {
		if err := ctx.PluginKVPurge(name); err != nil {
			return err
		}
		if err := ctx.db.Where("plugin_name = ?", name).Delete(&models.PluginState{}).Error; err != nil {
			return err
		}
	}
	if err := ctx.db.Delete(&models.PluginSource{}, row.ID).Error; err != nil {
		return err
	}
	ctx.Logger().Info("system", "plugin", nil, name, "git-installed plugin uninstalled", map[string]interface{}{"purged": purge})
	return nil
}

// StartPluginUpdateChecker runs CheckPluginUpdates for every source on an
// interval, the first time a few minutes after boot. The returned function
// stops it. A zero interval still restores the badge for manual checks.
func (ctx *MahresourcesContext) StartPluginUpdateChecker(interval time.Duration) func() {
	if ctx.pluginSources == nil || ctx.pluginManager == nil {
		return func() {}
	}
	ctx.refreshPluginUpdateCount()
	if interval <= 0 {
		return func() {}
	}
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		wait := pluginUpdateFirstCheck
		if interval < wait {
			wait = interval
		}
		timer := time.NewTimer(wait)
		defer timer.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-timer.C:
			}
			if ctx.pluginSources.git.Available() == nil {
				if _, err := ctx.CheckPluginUpdates(runCtx, ""); err != nil {
					log.Printf("[plugin] warning: background update check failed: %v", err)
				}
			}
			timer.Reset(interval)
		}
	}()
	// Bounded: a check waits for the service lock, and an update holding it
	// is only as quick as the plugin's init(). Shutdown does not wait on that.
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			log.Printf("[plugin] warning: the update checker did not stop within 10s; not waiting for it")
		}
	}
}

// Test hooks: an injected pause at a named point, so tests can interleave
// operations deterministically instead of racing them.
var (
	pluginUpdateTestHook func(stage string)
	pluginCheckTestHook  func()
)
