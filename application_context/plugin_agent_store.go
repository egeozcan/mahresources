package application_context

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"mahresources/plugin_system"
)

// The requests agent tasks have prepared, in memory only
// (docs/plans/2026-12-30-plugin-agent.md, "A request and its states"):
//
//	ready → sending → answered → finished
//	  ↑________|          |
//	  ↑___________________|  (done asked for one more message)
//
// Only ready has tokens, and only GET review mints them. Everything here is guarded
// by one mutex; what runs long (the provider, the plugin's Lua) runs outside it.

const (
	pluginAgentOpenRequests    = 2
	pluginAgentMaxAnswers      = 6
	pluginAgentAccountMaxBytes = 64 << 20
	pluginAgentTotalMaxBytes   = 256 << 20
)

// PluginAgentOwner says whose a request is: the account the limits count for, and
// the browser session that prepared it, which alone gets at it. Session is a hash of
// the session cookie with what the account may see, or "" with sign-in off, where the
// random id has to do: Account is an address there, and a phone changes it.
type PluginAgentOwner struct {
	Account, Session string
}

type pluginAgentState string

const (
	pluginAgentReady    pluginAgentState = "ready"
	pluginAgentSending  pluginAgentState = "sending"
	pluginAgentAnswered pluginAgentState = "answered"
	pluginAgentFinished pluginAgentState = "finished"
)

// pluginAgentPart is one part of a message as it goes out: a text, or a picture or
// document. Material is text from elsewhere, which stands between markers.
type pluginAgentPart struct {
	text     string
	name     string // of the material
	material bool
	file     *PluginAgentFile
	number   int // of the file among all that are attached
}

// pluginAgentTurn is one message of the person's and the answer to it.
type pluginAgentTurn struct {
	message []pluginAgentPart
	code    string // of the markers in it
	answer  string
}

// pluginAgentConversation is what a follow-up starts from.
type pluginAgentConversation struct {
	id           string
	owner        PluginAgentOwner
	plugin, task string
	generation   uint64
	provider     string
	instructions string
	schema       json.RawMessage
	turns        []pluginAgentTurn
	previous     any
	state        any
	entity       *plugin_system.AgentEntity
	lastUsed     time.Time
	size         int64
}

type pluginAgentRequest struct {
	id         string
	owner      PluginAgentOwner
	info       plugin_system.AgentTaskInfo
	pluginName string // as people know it
	plainHTTP  bool

	params     map[string]any
	paramsSize int64 // as JSON
	files      []*PluginAgentFile
	resources  []*PluginAgentFile
	entity     *plugin_system.AgentEntity

	instructions string
	schema       json.RawMessage
	luaState     any
	message      []pluginAgentPart
	code         string
	notSent      []string

	state   pluginAgentState
	changed time.Time
	size    int64

	// destinations are those the window showed last, and tokens the hashes of the
	// one-time send tokens it was given for them, by provider.
	destinations []pluginAIDestination
	tokens       map[string][32]byte
	// chosen is who the last Send was for, which the window keeps for the next.
	chosen pluginAIDestination
	// outcome is what the window says about the last try, and stopOther that the next
	// Send stops the account's other running call.
	outcome   string
	stopOther bool
	call      *pluginAgentCall // while sending

	conversationID string
	conversation   *pluginAgentConversation // once there is an answer
	turnsBefore    int                      // of the conversation when this message was prepared
	reply          any
	doneFailed     bool
	finishing      chan struct{} // closed when the running done has ended
	result         json.RawMessage
	hasNext        bool // done asked for the message that is waiting now
}

// pluginAgentCall is one approved call, from Send to its answer.
type pluginAgentCall struct {
	cancel         context.CancelCauseFunc
	started, asked time.Time
	destination    pluginAIDestination
}

func (r *pluginAgentRequest) set(state pluginAgentState, now time.Time) {
	r.state, r.changed = state, now
}

// pluginAgentStore holds requests and conversations. The durations are fields so
// that a test can shorten them.
type pluginAgentStore struct {
	mu            sync.Mutex
	requests      map[string]*pluginAgentRequest
	conversations map[string]*pluginAgentConversation
	sweeper       *time.Timer

	now              func() time.Time
	requestLife      time.Duration
	conversationLife time.Duration
	accountMax       int64
	totalMax         int64
}

func newPluginAgentStore() *pluginAgentStore {
	return &pluginAgentStore{
		requests: map[string]*pluginAgentRequest{}, conversations: map[string]*pluginAgentConversation{},
		now: time.Now, requestLife: 10 * time.Minute, conversationLife: 30 * time.Minute,
		accountMax: pluginAgentAccountMaxBytes, totalMax: pluginAgentTotalMaxBytes,
	}
}

func newPluginAgentID() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("plugin agent: no randomness: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// sweepLocked forgets what is over, and keeps a timer running while there is
// anything left, so that nobody's photos lie in memory because nobody came back.
func (s *pluginAgentStore) sweepLocked() {
	now := s.now()
	for id, r := range s.requests {
		if r.state != pluginAgentSending && r.finishing == nil && now.Sub(r.changed) >= s.requestLife {
			delete(s.requests, id)
		}
	}
	for id, c := range s.conversations {
		if now.Sub(c.lastUsed) >= s.conversationLife && !s.inUseLocked(c) {
			delete(s.conversations, id)
		}
	}
	if s.sweeper != nil {
		s.sweeper.Stop()
		s.sweeper = nil
	}
	if len(s.requests)+len(s.conversations) > 0 {
		s.sweeper = time.AfterFunc(time.Minute, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.sweepLocked()
		})
	}
}

func (s *pluginAgentStore) inUseLocked(c *pluginAgentConversation) bool {
	for _, r := range s.requests {
		if r.conversation == c && r.state != pluginAgentFinished {
			return true
		}
	}
	return false
}

// findLocked answers a request to the browser session that prepared it, and nil to
// everybody else, whoever they are.
func (s *pluginAgentStore) findLocked(owner PluginAgentOwner, plugin, id string) *pluginAgentRequest {
	s.sweepLocked()
	r := s.requests[id]
	if r == nil || r.owner.Session != owner.Session || r.info.Plugin != plugin {
		return nil
	}
	return r
}

func (s *pluginAgentStore) conversationLocked(owner PluginAgentOwner, plugin, task, id string) *pluginAgentConversation {
	s.sweepLocked()
	c := s.conversations[id]
	if c == nil || c.owner.Session != owner.Session || c.plugin != plugin || c.task != task {
		return nil
	}
	return c
}

func (s *pluginAgentStore) heldLocked(account string) (own, total int64) {
	for _, r := range s.requests {
		total += r.size
		if r.owner.Account == account {
			own += r.size
		}
	}
	for _, c := range s.conversations {
		total += c.size
		if c.owner.Account == account {
			own += c.size
		}
	}
	return own, total
}

var errPluginAgentNoRoom = &PluginAgentProblem{Code: PluginAgentTooLarge,
	Message: "This is more than can be kept at once. Close other requests, or attach less."}

var errPluginAgentServerFull = &PluginAgentProblem{Code: PluginAgentBusy,
	Message: "The server is busy with other requests. Try again in a few minutes."}

// addLocked puts a request into the store. A third one of an account replaces its
// oldest, a finished one before one that waits and that before one whose answer is
// paid for, and never one that is sending. Idle conversations make room.
func (s *pluginAgentStore) addLocked(r *pluginAgentRequest) error {
	s.sweepLocked()
	for {
		var oldest *pluginAgentRequest
		open := 0
		for _, other := range s.requests {
			if other.owner.Account != r.owner.Account {
				continue
			}
			open++
			if other.state == pluginAgentSending || other.finishing != nil {
				continue
			}
			if oldest == nil || replaceRank(other) < replaceRank(oldest) || replaceRank(other) == replaceRank(oldest) && other.changed.Before(oldest.changed) {
				oldest = other
			}
		}
		if open < pluginAgentOpenRequests {
			break
		}
		if oldest == nil {
			return &PluginAgentProblem{Code: PluginAgentLimited, Message: "Two requests of yours are still running. Wait for one of them, or stop it."}
		}
		delete(s.requests, oldest.id)
	}
	for {
		own, total := s.heldLocked(r.owner.Account)
		tooMuch := own+r.size > s.accountMax
		if !tooMuch && total+r.size <= s.totalMax {
			break
		}
		if !s.dropIdleConversationLocked(r, tooMuch) {
			if tooMuch {
				return errPluginAgentNoRoom
			}
			return errPluginAgentServerFull
		}
	}
	s.requests[r.id] = r
	s.sweepLocked()
	return nil
}

func replaceRank(r *pluginAgentRequest) int {
	switch r.state {
	case pluginAgentFinished:
		return 0
	case pluginAgentReady:
		return 1
	}
	return 2
}

// dropIdleConversationLocked forgets the oldest conversation nobody has open, of the
// account first and, when the whole store is full, of anybody.
func (s *pluginAgentStore) dropIdleConversationLocked(r *pluginAgentRequest, ownOnly bool) bool {
	var oldest *pluginAgentConversation
	better := func(c *pluginAgentConversation) bool {
		if oldest == nil {
			return true
		}
		mine, his := c.owner.Account == r.owner.Account, oldest.owner.Account == r.owner.Account
		if mine != his {
			return mine
		}
		return c.lastUsed.Before(oldest.lastUsed)
	}
	for _, c := range s.conversations {
		if c == r.conversation || s.inUseLocked(c) || ownOnly && c.owner.Account != r.owner.Account {
			continue
		}
		if better(c) {
			oldest = c
		}
	}
	if oldest == nil {
		return false
	}
	delete(s.conversations, oldest.id)
	return true
}

// mintLocked gives a ready request new tokens, one for each destination, and drops
// all earlier ones.
func (r *pluginAgentRequest) mintLocked() map[string]string {
	out := make(map[string]string, len(r.destinations))
	r.tokens = make(map[string][32]byte, len(r.destinations))
	for _, d := range r.destinations {
		token := newPluginAgentID()
		r.tokens[d.Provider] = sha256.Sum256([]byte(token))
		out[d.Provider] = token
	}
	return out
}

// consumeLocked takes a token, and with it those of all destinations. It answers the
// provider the token was for, or "".
func (r *pluginAgentRequest) consumeLocked(token string) string {
	sum := sha256.Sum256([]byte(token))
	provider := ""
	for p, hash := range r.tokens {
		if subtle.ConstantTimeCompare(hash[:], sum[:]) == 1 {
			provider = p
		}
	}
	if provider != "" {
		r.tokens = nil
	}
	return provider
}

// runningLocked is the account's call in progress, if any.
func (s *pluginAgentStore) runningLocked(account string) *pluginAgentRequest {
	for _, r := range s.requests {
		if r.owner.Account == account && r.state == pluginAgentSending {
			return r
		}
	}
	return nil
}

// Why a call was ended from outside.
var (
	errPluginAgentStopped   = errors.New("stopped by the person")
	errPluginAgentNobody    = errors.New("nobody asked about it any more")
	errPluginAgentDiscarded = errors.New("discarded")
	errPluginAgentShutdown  = errors.New("the server is shutting down")
)

func partsSize(parts []pluginAgentPart) int64 {
	var size int64
	for _, p := range parts {
		size += int64(len(p.text) + len(p.name))
		if p.file != nil {
			size += int64(len(p.file.Data) + len(p.file.Text))
		}
	}
	return size
}
