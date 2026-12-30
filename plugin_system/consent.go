package plugin_system

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"mahresources/plugin_commands"
)

// ErrGrantsChanged is returned when a plugin declares more than the operator
// consented to. It is a refusal to load, not a warning: the whole point of
// storing consent is that editing plugin.lua must not widen a grant.
var ErrGrantsChanged = errors.New("plugin declares more than was consented to")

// ErrCommandConfirmationRequired is returned when enabling a command-bearing
// plugin without the separate acknowledgement required for service-account
// process execution.
var ErrCommandConfirmationRequired = errors.New("command confirmation required")

// CommandDisplay is the exact operator-facing command record returned by the
// enable API and rendered by the management page.
type CommandDisplay struct {
	Name           string   `json:"name"`
	DisplayArgv    string   `json:"argv"`
	TimeoutSeconds int64    `json:"timeoutSeconds"`
	Inputs         []string `json:"inputs,omitempty"`
}

// CommandConfirmationError carries the commands the operator must review.
type CommandConfirmationError struct {
	Commands []CommandDisplay
}

func (e *CommandConfirmationError) Error() string { return ErrCommandConfirmationRequired.Error() }
func (e *CommandConfirmationError) Unwrap() error { return ErrCommandConfirmationRequired }

// CommandDisplays derives display-only shell quoting from validated argv. The
// result is never execution data.
func CommandDisplays(m Manifest) []CommandDisplay {
	if len(m.Commands) == 0 {
		return nil
	}
	out := make([]CommandDisplay, 0, len(m.Commands))
	for _, command := range m.Commands {
		out = append(out, CommandDisplay{
			Name:           command.Name,
			DisplayArgv:    plugin_commands.ShellJoin(command.Argv),
			TimeoutSeconds: int64(command.Timeout / time.Second),
			Inputs:         append([]string(nil), command.Inputs...),
		})
	}
	return out
}

// Grants is what an operator consented to when they enabled a plugin, stored in
// PluginState.GrantsJSON.
//
// It is deliberately not a Manifest. A manifest is what a file currently says;
// this is a record of a decision, and it has to survive the file changing
// underneath it. Storing the manifest here would make the two drift into each
// other and lose exactly the distinction that makes consent mean anything.
type CommandGrant struct {
	Name            string   `json:"name"`
	Argv            []string `json:"argv"`
	TimeoutSeconds  int64    `json:"timeout_seconds"`
	SensitiveParams []string `json:"sensitive_params,omitempty"`
	// Inputs records the file names the operator agreed this command may be
	// given contents for. A record written before inputs existed has none, so
	// declaring one is a widening with no migration to write.
	Inputs []string `json:"inputs,omitempty"`
}

type Grants struct {
	// Legacy records that what was consented to was a plugin with no manifest
	// at all — the full mah surface. It is the maximum grant, so nothing a
	// manifest later declares exceeds it, with two exceptions legacy never had:
	// AllowPrivateHosts and CapAgent.
	Legacy bool `json:"legacy,omitempty"`

	APIVersion int `json:"api_version,omitempty"`

	// Capabilities is the *effective* set, after db:write implies db:read.
	// Storing the declared list instead would prompt an operator when a plugin
	// spells out an implication that was always in force.
	Capabilities []string `json:"capabilities,omitempty"`

	// Optional names the capabilities a manifest declares it can do without. It is
	// part of a declaration, and so of its fingerprint, and never of a record: there
	// an optional capability stands among Capabilities, among Refused, or in neither
	// when nobody has decided about it.
	Optional []string `json:"optional,omitempty"`

	// Refused names the optional capabilities an operator said no to. A name stays
	// here when a version stops declaring it, so that the answer is still there when
	// a later one asks again.
	Refused []string `json:"refused,omitempty"`

	// Network holds rules in their canonical display form. Empty means the
	// consent was to reach any public host, which is the *broadest* policy —
	// see CompareGrants, where this field's containment test is inverted.
	Network []string `json:"network,omitempty"`

	AllowPrivateHosts bool `json:"allow_private_hosts,omitempty"`

	Commands             []CommandGrant `json:"commands,omitempty"`
	CommandsAcknowledged bool           `json:"commands_acknowledged,omitempty"`
}

// GrantsFromManifest builds the record written when a plugin is enabled.
func GrantsFromManifest(m Manifest) Grants {
	if !m.Declared {
		return Grants{Legacy: true}
	}
	grants := Grants{
		APIVersion:        m.APIVersion,
		Capabilities:      effectiveCapabilities(m.CapabilityList).Sorted(),
		Network:           m.NetworkDisplay(),
		AllowPrivateHosts: m.AllowPrivateHosts,
	}
	if len(m.OptionalList) > 0 {
		grants.Optional = newCapabilitySet(m.OptionalList).Sorted()
	}
	for _, command := range m.Commands {
		grants.Commands = append(grants.Commands, CommandGrant{
			Name:            command.Name,
			Argv:            append([]string(nil), command.Argv...),
			TimeoutSeconds:  int64(command.Timeout / time.Second),
			SensitiveParams: append([]string(nil), command.SensitiveParams...),
			Inputs:          append([]string(nil), command.Inputs...),
		})
	}
	return grants
}

// covers reports whether the consent holds a capability a manifest requires.
func (g Grants) covers(capability string) bool {
	if slices.Contains(g.Capabilities, capability) {
		return true
	}
	return g.Legacy && !g.refuses(capability) && legacyCapabilities().Has(capability)
}

func (g Grants) refuses(capability string) bool { return slices.Contains(g.Refused, capability) }

// allows reports whether the consent holds an optional capability. A refusal
// outweighs Capabilities, where db:read also stands because db:write implies it.
func (g Grants) allows(capability string) bool {
	return !g.refuses(capability) && g.covers(capability)
}

// CapabilitiesUnder is what a consent gives a plugin that declares m: what it
// requires, and of the optional capabilities those the consent allows. Whether
// the consent covers the required ones is CompareGrants' question.
func (m Manifest) CapabilitiesUnder(consented Grants) CapabilitySet {
	if !m.Declared {
		return legacyCapabilities()
	}
	names := slices.Clone(m.CapabilityList)
	for _, c := range m.OptionalList {
		if consented.allows(c) {
			names = append(names, c)
		}
	}
	return effectiveCapabilities(names)
}

// OptionalChoice says what an enable decides about optional capabilities. The
// zero value decides nothing: what the record before it says stands, and a name
// nobody decided about stays withheld.
type OptionalChoice struct {
	// Decide decides about every optional capability of the manifest: those in
	// Allowed are allowed, the others refused.
	Decide  bool
	Allowed []string
	// AllowUndecided allows what nobody decided about yet and leaves refused what
	// is refused.
	AllowUndecided bool
}

// ErrNotOptional is returned for a decision about a capability the plugin does
// not declare as optional.
var ErrNotOptional = errors.New("not an optional capability of this plugin")

// withOptional completes the record of an enable: g, which holds what m
// requires, takes over or decides about what m can do without. prior is the
// record it replaces, empty when there is none.
func (g Grants) withOptional(m Manifest, prior Grants, choice OptionalChoice) (Grants, error) {
	for _, c := range choice.Allowed {
		if !slices.Contains(m.OptionalList, c) {
			return Grants{}, fmt.Errorf("%q: %w", c, ErrNotOptional)
		}
	}
	g.Optional = nil
	g.Refused = nil
	allowed := slices.Clone(m.CapabilityList)
	refused := slices.Clone(prior.Refused)
	for _, c := range m.OptionalList {
		var allow, refuse bool
		switch {
		case choice.Decide:
			allow = slices.Contains(choice.Allowed, c)
			refuse = !allow
		case choice.AllowUndecided:
			allow = !prior.refuses(c)
		default:
			allow = prior.allows(c)
		}
		if allow {
			allowed = append(allowed, c)
		}
		if refuse {
			refused = append(refused, c)
		}
	}
	// What is held by name is no longer refused, a former optional capability that
	// is required and approved now included. db:read that comes with an allowed
	// db:write stays refused by itself: taking back db:write takes it back too.
	required := effectiveCapabilities(m.CapabilityList)
	for _, c := range refused {
		if !required.Has(c) && !slices.Contains(allowed, c) {
			g.Refused = append(g.Refused, c)
		}
	}
	sort.Strings(g.Refused)
	g.Refused = slices.Compact(g.Refused)
	if m.Declared {
		g.Capabilities = effectiveCapabilities(allowed).Sorted()
	}
	return g, nil
}

// OptionalCapability is what became of one optional capability of a plugin.
type OptionalCapability struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// State is one of the OptionalState values.
	State string `json:"state"`
}

const (
	OptionalAllowed   = "allowed"
	OptionalRefused   = "refused"
	OptionalUndecided = "undecided"
	// OptionalIncluded is a refused db:read whose plugin holds db:write, which
	// implies it.
	OptionalIncluded = "included"
)

// OptionalCapabilities reports what the record says about each optional
// capability of m.
func OptionalCapabilities(m Manifest, record Grants) []OptionalCapability {
	var out []OptionalCapability
	held := m.CapabilitiesUnder(record)
	for _, c := range newCapabilitySet(m.OptionalList).Sorted() {
		state := OptionalUndecided
		switch {
		case record.allows(c):
			state = OptionalAllowed
		case held.Has(c):
			state = OptionalIncluded
		case record.refuses(c):
			state = OptionalRefused
		}
		out = append(out, OptionalCapability{Name: c, Label: CapabilityLabels[c], State: state})
	}
	return out
}

// GrantsForEnable builds the record of an enable: what the manifest requires,
// what choice makes of the optional capabilities against the record it replaces
// (prior, empty when there is none), and the explicit command acknowledgement.
// Merely deriving grants from a manifest never acknowledges commands, so
// discovery and startup code cannot manufacture the operator's gesture.
func GrantsForEnable(m Manifest, confirmCommands bool, prior Grants, choice OptionalChoice) (Grants, error) {
	grants, err := GrantsFromManifest(m).withOptional(m, prior, choice)
	if err != nil {
		return Grants{}, err
	}
	if len(m.Commands) == 0 {
		return grants, nil
	}
	if !confirmCommands {
		return Grants{}, &CommandConfirmationError{Commands: CommandDisplays(m)}
	}
	grants.CommandsAcknowledged = true
	return grants, nil
}

// NetworkDisplay renders the declared allowlist in canonical form, so a rule
// respelled between two loads compares equal instead of prompting an operator
// about a rename.
func (m Manifest) NetworkDisplay() []string {
	if len(m.rules) == 0 {
		return nil
	}
	out := make([]string, 0, len(m.rules))
	for _, r := range m.rules {
		out = append(out, r.Display())
	}
	sort.Strings(out)
	return dedupeSorted(out)
}

// Display renders a rule the way an operator should read it.
func (r NetworkRule) Display() string {
	switch r.kind {
	case ruleHost:
		return r.host
	case ruleWildcard:
		return "*." + r.host
	case ruleIP:
		return r.ip.String()
	case ruleCIDR:
		return r.raw
	}
	return r.raw
}

// Marshal renders the record for storage.
func (g Grants) Marshal() (string, error) {
	b, err := json.Marshal(g)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ParseGrants reads a stored consent record.
//
// The second return distinguishes "no record" from "a record granting nothing",
// and the distinction decides an upgrade: absent is grandfathered for ordinary
// capabilities but never for commands, while an empty record is a real decision
// and is enforced. A record that is present but
// unreadable is an error rather than an absence — grandfathering corruption
// would re-grant whatever the file now asks for, which is what anyone able to
// corrupt the column would want.
func ParseGrants(stored string) (Grants, bool, error) {
	trimmed := strings.TrimSpace(stored)
	if trimmed == "" || trimmed == "null" {
		return Grants{}, false, nil
	}

	var g Grants
	if err := json.Unmarshal([]byte(trimmed), &g); err != nil {
		return Grants{}, true, fmt.Errorf("stored consent is not readable: %w", err)
	}
	// The network entries are matched against, so an entry that cannot be
	// parsed cannot be enforced. Refusing here means such a record can never
	// silently behave as "no restriction".
	for _, entry := range g.Network {
		if _, err := canonicalNetworkKey(entry); err != nil {
			return Grants{}, true, fmt.Errorf("stored consent names an unusable network rule %q: %w", entry, err)
		}
	}
	return g, true, nil
}

// GrantDelta is the amount by which a declaration exceeds what was consented to.
// Every field is a widening; narrowings are not recorded because they load.
type GrantDelta struct {
	NewCapabilities []string
	NewNetwork      []string
	// NetworkWidened is the inverted case: consent named specific hosts and the
	// declaration now names none, which means any public host.
	NetworkWidened   bool
	PrivateHosts     bool
	APIVersionRaised bool
	// LostManifest is a plugin that deleted its api_version, jumping back to the
	// full mah surface.
	LostManifest bool
	// ChangedCommands names declarations that were added or changed relative to
	// the explicit command acknowledgement. Removing a command is a narrowing.
	ChangedCommands []string
	// NewOptional names optional capabilities nobody has decided about. It is for
	// the review and no widening: they stay withheld until somebody allows them.
	NewOptional []string
}

// Empty reports whether the declaration is covered by the consent.
func (d GrantDelta) Empty() bool {
	return len(d.NewCapabilities) == 0 &&
		len(d.NewNetwork) == 0 &&
		!d.NetworkWidened &&
		!d.PrivateHosts &&
		!d.APIVersionRaised &&
		!d.LostManifest &&
		len(d.ChangedCommands) == 0
}

// Describe renders the delta for an operator, as the manage UI's
// "requires re-consent" line and as the load-refusal log entry.
func (d GrantDelta) Describe() string {
	var parts []string
	if d.LostManifest {
		parts = append(parts, "it no longer declares a manifest, so it is asking for the full plugin surface again (legacy mode)")
	}
	if len(d.NewCapabilities) > 0 {
		labels := make([]string, 0, len(d.NewCapabilities))
		for _, c := range d.NewCapabilities {
			if label, ok := CapabilityLabels[c]; ok {
				labels = append(labels, fmt.Sprintf("%s (%s)", c, label))
				continue
			}
			labels = append(labels, c)
		}
		parts = append(parts, "new capabilities: "+strings.Join(labels, ", "))
	}
	if d.NetworkWidened {
		parts = append(parts, "it dropped its network allowlist, so it may now reach any public host")
	}
	if len(d.NewNetwork) > 0 {
		parts = append(parts, "new network hosts: "+strings.Join(d.NewNetwork, ", "))
	}
	if d.PrivateHosts {
		parts = append(parts, "it now asks to reach private network addresses, including services on this machine")
	}
	if d.APIVersionRaised {
		parts = append(parts, "it raised its api_version")
	}
	if len(d.ChangedCommands) > 0 {
		parts = append(parts, "new or changed commands: "+strings.Join(d.ChangedCommands, ", "))
	}
	if len(d.NewOptional) > 0 {
		parts = append(parts, "optional capabilities, withheld until they are allowed: "+strings.Join(d.NewOptional, ", "))
	}
	if len(parts) == 0 {
		return "no change"
	}
	return strings.Join(parts, "; ")
}

// CompareGrants reports how far a declaration exceeds a stored consent.
//
// The containment test is not the same relation on every field, and two of them
// are not plain subset:
//
//   - Network inverts. An empty list means "any public host" — the broadest
//     policy — so a plugin that drops its list has widened to the whole
//     internet, while subset logic would read the empty list as contained.
//   - Legacy is the maximum grant, so legacy → manifest is a narrowing and
//     loads, while manifest → legacy is the largest widening there is. What
//     legacy never had is AllowPrivateHosts and CapAgent, which therefore widen
//     even out of legacy.
func CompareGrants(consented Grants, declared Manifest) GrantDelta {
	var d GrantDelta
	declaredGrants := GrantsFromManifest(declared)

	if declaredGrants.Legacy && !consented.Legacy {
		// Everything else is subsumed: legacy grants all of it.
		d.LostManifest = true
		return d
	}

	// Command declarations are compared before the legacy short-circuit. Legacy
	// mah access never included service-account process execution, and an old
	// record cannot acknowledge a command merely by being broad elsewhere.
	consentedCommands := make(map[string]CommandGrant, len(consented.Commands))
	for _, command := range consented.Commands {
		consentedCommands[command.Name] = command
	}
	for _, command := range declaredGrants.Commands {
		stored, ok := consentedCommands[command.Name]
		if !consented.CommandsAcknowledged || !ok || !sameCommandGrant(stored, command) {
			d.ChangedCommands = append(d.ChangedCommands, command.Name)
		}
	}
	sort.Strings(d.ChangedCommands)

	// Checked before the legacy short-circuit below, because it is the one
	// widening that legacy consent does not already cover.
	if declaredGrants.AllowPrivateHosts && !consented.AllowPrivateHosts {
		d.PrivateHosts = true
	}

	// Before it too: covers knows what a legacy consent leaves out.
	for _, c := range declaredGrants.Capabilities {
		if !consented.covers(c) {
			d.NewCapabilities = append(d.NewCapabilities, c)
		}
	}
	sort.Strings(d.NewCapabilities)
	for _, c := range declaredGrants.Optional {
		if !consented.allows(c) && !consented.refuses(c) {
			d.NewOptional = append(d.NewOptional, c)
		}
	}

	if consented.Legacy {
		// The operator consented to the full surface. Nothing a manifest
		// declares about hosts or api_version exceeds that.
		return d
	}

	switch {
	case len(consented.Network) == 0:
		// Consent was unrestricted; no list can exceed it.
	case len(declaredGrants.Network) == 0:
		d.NetworkWidened = true
	default:
		allowed := make(map[string]struct{}, len(consented.Network))
		for _, entry := range consented.Network {
			key, err := canonicalNetworkKey(entry)
			if err != nil {
				// ParseGrants refuses these, so reaching here means a record
				// built in process. Treat it as granting nothing rather than
				// as granting everything.
				continue
			}
			allowed[key] = struct{}{}
		}
		for _, entry := range declaredGrants.Network {
			key, err := canonicalNetworkKey(entry)
			if err != nil {
				d.NewNetwork = append(d.NewNetwork, entry)
				continue
			}
			if _, ok := allowed[key]; !ok {
				d.NewNetwork = append(d.NewNetwork, entry)
			}
		}
		sort.Strings(d.NewNetwork)
	}

	if declaredGrants.APIVersion > consented.APIVersion {
		d.APIVersionRaised = true
	}

	return d
}

// ConsentStore is where an operator's consent outlives the process.
//
// It is an interface for the same reason EntityQuerier and KVStore are: the
// manager must not reach up into the layer that owns the database. The
// application_context implementation reads and writes PluginState.GrantsJSON.
type ConsentStore interface {
	// ConsentFor returns the stored record. The bool distinguishes "no record"
	// — grandfathered for ordinary capabilities but refused for commands — from
	// "a record granting nothing", which is enforced.
	ConsentFor(pluginName string) (Grants, bool, error)
	// RecordConsent persists what the operator agreed to.
	RecordConsent(pluginName string, granted Grants) error
	// Persistent reports whether consent survives process restart. Command
	// execution is refused when this is false.
	Persistent() bool
}

// memoryConsentStore is the default, so a manager built without a database
// still runs the same code path rather than a skip-the-check branch.
//
// The alternative — treating an unset store as "consent disabled" — is a
// fail-open default in security code, and the one deployment that forgot to
// wire it would silently enforce nothing. Here an unwired manager behaves like
// a fresh database instead: the first load grandfathers and records, and every
// later widening in the same process is refused.
type memoryConsentStore struct {
	mu      sync.Mutex
	records map[string]Grants
}

func newMemoryConsentStore() *memoryConsentStore {
	return &memoryConsentStore{records: make(map[string]Grants)}
}

func (s *memoryConsentStore) ConsentFor(pluginName string) (Grants, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.records[pluginName]
	return g, ok, nil
}

func (s *memoryConsentStore) Persistent() bool { return false }

func (s *memoryConsentStore) RecordConsent(pluginName string, granted Grants) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records[pluginName] = granted
	return nil
}

// SetConsentStore installs the persistent consent store. Called once at wiring
// time, like SetEntityQuerier.
func (pm *PluginManager) SetConsentStore(store ConsentStore) {
	if store == nil {
		return
	}
	pm.consent.Store(store)
}

func (pm *PluginManager) consentStore() ConsentStore {
	if v := pm.consent.Load(); v != nil {
		if store, ok := v.(ConsentStore); ok && store != nil {
			return store
		}
	}
	return pm.fallbackConsent
}

// enforceConsent refuses a load that declares more than was consented to, and
// answers the capabilities the consent gives the plugin.
//
// The manifest passed here must be the LOAD-TIME one — the manifest the running
// VM actually declared, already proved equal to both the discovered copy and
// the live re-read — never DiscoveredPlugin.Manifest. The two can differ
// without the file changing, because the declaration is Lua that runs twice,
// and comparing against the discovered copy would check one manifest while
// installing the grants of another.
func (pm *PluginManager) enforceConsent(name string, loadTime Manifest) (CapabilitySet, error) {
	store := pm.consentStore()

	// Not re-wrapped with the plugin name: a real ConsentStore already names it,
	// and doubling the prefix makes the message read like two failures.
	consented, present, err := store.ConsentFor(name)
	if err != nil {
		return nil, err
	}

	if len(loadTime.Commands) > 0 {
		if !store.Persistent() {
			return nil, fmt.Errorf("%w: command execution requires a persistent consent store", ErrGrantsChanged)
		}
		if !present {
			return nil, fmt.Errorf("%w: commands require explicit acknowledgement; re-enable %s to review them", ErrGrantsChanged, name)
		}
	}

	if !present {
		// Grandfather. Every row predating the GrantsJSON column reads this
		// way, and refusing them would turn the release that tightens plugin
		// security into an outage that disables every plugin in every
		// deployment. It is sound rather than merely convenient: before this
		// release those plugins ran with the entire mah surface and no egress
		// control, so recording their declared set is strictly a reduction.
		//
		// What those plugins ran with is what a legacy consent covers, so CapAgent
		// is not in it: required, it is refused with nothing recorded, and
		// optional, it is left undecided.
		if loadTime.Capabilities().Has(CapAgent) {
			return nil, fmt.Errorf("%w: %s requires explicit approval; re-enable %s to review it", ErrGrantsChanged, CapAgent, name)
		}
		granted, err := GrantsFromManifest(loadTime).withOptional(loadTime, Grants{Legacy: true}, OptionalChoice{})
		if err != nil {
			return nil, err
		}
		if err := store.RecordConsent(name, granted); err != nil {
			// Fail closed. If the record cannot be written, the next load
			// grandfathers again, and a widening in between would be accepted
			// silently — which is the one thing consent exists to prevent.
			return nil, err
		}
		log.Printf("[plugin] %s: no consent on record — granting what it declares now (%s) "+
			"and recording it. Any later widening will need re-enabling.",
			name, describeGrants(granted))
		return loadTime.CapabilitiesUnder(granted), nil
	}

	if delta := CompareGrants(consented, loadTime); !delta.Empty() {
		return nil, fmt.Errorf("%w: %s. Re-enable %s to consent to it",
			ErrGrantsChanged, delta.Describe(), name)
	}
	return loadTime.CapabilitiesUnder(consented), nil
}

// describeGrants renders a record for the load log.
func describeGrants(g Grants) string {
	if g.Legacy {
		return "no manifest, full access"
	}
	parts := []string{"capabilities: " + strings.Join(g.Capabilities, ", ")}
	if len(g.Network) == 0 {
		parts = append(parts, "network: any public host")
	} else {
		parts = append(parts, "network: "+strings.Join(g.Network, ", "))
	}
	if g.AllowPrivateHosts {
		parts = append(parts, "may reach private addresses")
	}
	return strings.Join(parts, "; ")
}

// canonicalNetworkKey renders one stored entry in the same normalized,
// kind-tagged form the policy fingerprint uses, so two spellings of one rule
// compare equal and a hostname never compares equal to an address.
func sameCommandGrant(a, b CommandGrant) bool {
	if a.Name != b.Name || a.TimeoutSeconds != b.TimeoutSeconds || len(a.Argv) != len(b.Argv) {
		return false
	}
	for i := range a.Argv {
		if a.Argv[i] != b.Argv[i] {
			return false
		}
	}
	return sameStringSet(a.SensitiveParams, b.SensitiveParams) && sameStringSet(a.Inputs, b.Inputs)
}

// sameStringSet compares two name lists as sets, because their order is
// display order and never meaning: a respelled list is one decision.
func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string(nil), a...)
	y := append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

func canonicalNetworkKey(entry string) (string, error) {
	rule, err := parseNetworkRule(entry)
	if err != nil {
		return "", err
	}
	return rule.canonical(), nil
}
