package application_context

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"mahresources/plugin_system"
)

// agentStoreAt is a store whose clock the test turns.
func agentStoreAt(now *time.Time) *pluginAgentStore {
	s := newPluginAgentStore()
	s.now = func() time.Time { return *now }
	return s
}

func agentRequestOf(account string, state pluginAgentState, now time.Time) *pluginAgentRequest {
	r := &pluginAgentRequest{id: newPluginAgentID(), owner: PluginAgentOwner{Account: account, Session: account + "'s browser"}, info: plugin_system.AgentTaskInfo{Plugin: "p", ID: "t"}}
	r.set(state, now)
	return r
}

func (s *pluginAgentStore) has(r *pluginAgentRequest) bool { return s.requests[r.id] == r }

func TestPluginAgentStoreForgets(t *testing.T) {
	now := time.Unix(1000, 0)
	s := agentStoreAt(&now)
	ready, sending, held := agentRequestOf("a", pluginAgentReady, now), agentRequestOf("b", pluginAgentSending, now), agentRequestOf("c", pluginAgentAnswered, now)
	idle := &pluginAgentConversation{id: "idle", owner: ready.owner, lastUsed: now}
	used := &pluginAgentConversation{id: "used", owner: held.owner, lastUsed: now}
	held.conversation = used
	for _, r := range []*pluginAgentRequest{ready, sending, held} {
		if err := s.addLocked(r); err != nil {
			t.Fatal(err)
		}
	}
	s.conversations["idle"], s.conversations["used"] = idle, used

	now = now.Add(9 * time.Minute)
	held.set(pluginAgentAnswered, now) // the ten minutes count from the last change
	now = now.Add(2 * time.Minute)
	s.sweepLocked()
	if s.has(ready) || !s.has(sending) || !s.has(held) {
		t.Errorf("after eleven minutes: ready kept %v, sending kept %v, changed two minutes ago kept %v", s.has(ready), s.has(sending), s.has(held))
	}
	now = now.Add(20 * time.Minute)
	held.set(pluginAgentAnswered, now)
	s.sweepLocked()
	if s.conversations["idle"] != nil || s.conversations["used"] == nil {
		t.Error("after half an hour an idle conversation goes and one with an open request stays")
	}
	if s.sweeper == nil {
		t.Error("nothing would sweep what is left")
	}
}

func TestPluginAgentRequestBelongsToItsSession(t *testing.T) {
	now := time.Unix(1000, 0)
	s := agentStoreAt(&now)
	r := agentRequestOf("a", pluginAgentReady, now)
	if err := s.addLocked(r); err != nil {
		t.Fatal(err)
	}
	if s.findLocked(r.owner, "p", r.id) != r {
		t.Error("its own session does not find it")
	}
	if s.findLocked(PluginAgentOwner{Account: "a", Session: "another browser"}, "p", r.id) != nil {
		t.Error("another session of the same account finds it")
	}
	if s.findLocked(r.owner, "q", r.id) != nil {
		t.Error("another plugin's route finds it")
	}
	// With sign-in off the account is an address, and that may change.
	off := agentRequestOf("ip:1", pluginAgentReady, now)
	off.owner.Session = ""
	if err := s.addLocked(off); err != nil {
		t.Fatal(err)
	}
	if s.findLocked(PluginAgentOwner{Account: "ip:2"}, "p", off.id) != off {
		t.Error("a phone that changed its address lost its request")
	}
	if s.findLocked(PluginAgentOwner{Account: "ip:1"}, "p", r.id) != nil {
		t.Error("a request without a session finds one that has one")
	}
}

func TestPluginAgentThirdRequestReplacesTheOldest(t *testing.T) {
	now := time.Unix(1000, 0)
	for _, c := range []struct {
		first, second pluginAgentState
		goes          int // 0 for none
	}{
		{pluginAgentReady, pluginAgentReady, 1},
		{pluginAgentReady, pluginAgentFinished, 2},
		{pluginAgentAnswered, pluginAgentReady, 2},
		{pluginAgentSending, pluginAgentAnswered, 2},
		{pluginAgentSending, pluginAgentSending, 0},
	} {
		s := agentStoreAt(&now)
		first, second := agentRequestOf("a", c.first, now), agentRequestOf("a", c.second, now.Add(time.Second))
		third, other := agentRequestOf("a", pluginAgentReady, now), agentRequestOf("b", pluginAgentReady, now.Add(-time.Second))
		for _, r := range []*pluginAgentRequest{other, first, second} {
			if err := s.addLocked(r); err != nil {
				t.Fatal(err)
			}
		}
		err := s.addLocked(third)
		if (err != nil) != (c.goes == 0) || s.has(first) != (c.goes != 1) || s.has(second) != (c.goes != 2) || !s.has(other) {
			t.Errorf("%s then %s: err %v, first kept %v, second kept %v, another account's kept %v", c.first, c.second, err, s.has(first), s.has(second), s.has(other))
		}
	}
}

func TestPluginAgentMemory(t *testing.T) {
	now := time.Unix(1000, 0)
	s := agentStoreAt(&now)
	s.accountMax, s.totalMax = 100, 250
	talk := func(account, id string, size int64, age time.Duration) {
		s.conversations[id] = &pluginAgentConversation{id: id, owner: PluginAgentOwner{Account: account}, size: size, lastUsed: now.Add(-age)}
	}
	add := func(account string, size int64) error {
		r := agentRequestOf(account, pluginAgentReady, now)
		r.size = size
		return s.addLocked(r)
	}
	talk("a", "older", 40, 2*time.Minute)
	talk("a", "newer", 40, time.Minute)
	if err := add("a", 50); err != nil {
		t.Fatal(err)
	}
	if s.conversations["older"] != nil || s.conversations["newer"] == nil {
		t.Error("the oldest conversation should have made room, and no other")
	}
	var problem *PluginAgentProblem
	if err := add("a", 101); !errors.As(err, &problem) || problem.Code != PluginAgentTooLarge {
		t.Errorf("more than an account may hold: %v", err)
	}
	talk("b", "b1", 90, time.Minute)
	if err := add("c", 100); err != nil {
		t.Fatal(err)
	}
	// 50 of a's request and 100 of c's are held, so another account's idle talk goes.
	if err := add("d", 90); err != nil || s.conversations["b1"] != nil {
		t.Errorf("full: err %v, idle conversation kept %v", err, s.conversations["b1"] != nil)
	}
	if err := add("e", 90); !errors.As(err, &problem) || problem.Code != PluginAgentBusy {
		t.Errorf("a full server: %v", err)
	}
}

func TestPluginAgentTokens(t *testing.T) {
	r := agentRequestOf("a", pluginAgentReady, time.Now())
	r.destinations = []pluginAIDestination{{Provider: "openai"}, {Provider: "custom"}}
	first := r.mintLocked()
	second := r.mintLocked()
	if first["openai"] == second["openai"] || len(second) != 2 {
		t.Fatal("minting again must give new tokens")
	}
	for name, token := range map[string]string{"empty": "", "made up": strings.Repeat("0", 48), "of the minting before": first["openai"]} {
		if got := r.consumeLocked(token); got != "" {
			t.Errorf("a token that is %s was good for %s", name, got)
		}
	}
	// One Send, whoever asks how often, takes the tokens of every destination.
	var mu, wins = sync.Mutex{}, make(chan string, 50)
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			mu.Lock()
			defer mu.Unlock()
			if got := r.consumeLocked(second[[]string{"openai", "custom"}[i%2]]); got != "" {
				wins <- got
			}
		})
	}
	wg.Wait()
	if len(wins) != 1 {
		t.Errorf("%d of 50 sends were let through", len(wins))
	}
	if s := fmt.Sprintf("%+v", r.tokens); s != "map[]" {
		t.Errorf("tokens left over: %s", s)
	}
}
