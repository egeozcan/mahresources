package plugin_system

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// approve records an operator's enable of everything a discovered plugin
// declares, optional capabilities included. "agent" needs it: a load without a
// record grants every capability but that one.
func approve(t *testing.T, pm *PluginManager, name string) {
	t.Helper()
	dp := pm.GetDiscoveredPlugin(name)
	if dp == nil {
		t.Fatalf("plugin %q not discovered", name)
	}
	grants, err := GrantsForEnable(dp.Manifest, true, Grants{}, OptionalChoice{AllowUndecided: true})
	if err != nil {
		t.Fatalf("GrantsForEnable: %v", err)
	}
	if err := pm.consentStore().RecordConsent(name, grants); err != nil {
		t.Fatalf("RecordConsent: %v", err)
	}
}

// mustEnableApproved is mustEnable for a plugin whose capabilities need a record.
func mustEnableApproved(t *testing.T, dir, name, code string) *PluginManager {
	t.Helper()
	writePlugin(t, dir, name, code)
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatalf("NewPluginManager: %v", err)
	}
	t.Cleanup(pm.Close)
	approve(t, pm, name)
	if err := pm.EnablePlugin(name); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}
	return pm
}

func enableGrants(t *testing.T, m Manifest, prior Grants, choice OptionalChoice) Grants {
	t.Helper()
	g, err := GrantsForEnable(m, true, prior, choice)
	if err != nil {
		t.Fatalf("GrantsForEnable: %v", err)
	}
	return g
}

func assertNames(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestManifestReadsOptionalCapabilities(t *testing.T) {
	m, err := manifestFromLua(t, declaring(`capabilities = { "pages", "db:write" },
		optional_capabilities = { "agent", "kv", "db:read", "pages", "agnet", "agent" }`))
	if err != nil {
		t.Fatalf("an unknown optional capability must not stop the manifest: %v", err)
	}
	assertNames(t, "OptionalList", m.OptionalList, "agent", "kv")
	assertNames(t, "UnknownOptional", m.UnknownOptional, "agnet")
	if caps := m.Capabilities(); caps.Has(CapAgent) || caps.Has(CapKV) {
		t.Errorf("declaring a capability as optional grants it: %v", caps.Sorted())
	}
}

func TestManifestRefusesBadOptionalCapabilities(t *testing.T) {
	for name, code := range map[string]string{
		"commands":       declaring(`capabilities = { "db:write" }, optional_capabilities = { "commands" }`),
		"commands twice": declaring(`capabilities = { "commands" }, optional_capabilities = { "commands" }`),
		"a string":       declaring(`capabilities = {}, optional_capabilities = "agent"`),
		"a near miss":    declaring(`capabilities = {}, optional_capabilites = { "agent" }`),
		"no api_version": `plugin = { name = "x", version = "1.0", optional_capabilities = { "agent" } }`,
	} {
		if _, err := manifestFromLua(t, code); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestOptionalCapabilitiesArePartOfWhatIsReviewed(t *testing.T) {
	bare := manifestFor(t, declaring(`capabilities = { "pages" }`))
	optional := manifestFor(t, declaring(`capabilities = { "pages" }, optional_capabilities = { "agent" }`))
	if bare.Equal(optional) {
		t.Error("two manifests that differ in their optional capabilities compare equal")
	}
	if GrantsFingerprint(GrantsFromManifest(bare)) == GrantsFingerprint(GrantsFromManifest(optional)) {
		t.Error("an optional capability does not change the fingerprint an approval is bound to")
	}
	// Records and staged updates carry fingerprints made before the key existed.
	marshalled, err := GrantsFromManifest(bare).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(marshalled, "optional") || strings.Contains(marshalled, "refused") {
		t.Errorf("a plugin without optional capabilities got new fields in its grants: %s", marshalled)
	}
}

func TestAnEnableDecidesAboutOptionalCapabilities(t *testing.T) {
	m := manifestFor(t, declaring(`capabilities = { "pages" }, optional_capabilities = { "agent", "kv", "http" }`))
	refusedKV := Grants{Capabilities: []string{"pages", "http"}, Refused: []string{"kv"}}

	for name, tc := range map[string]struct {
		prior           Grants
		choice          OptionalChoice
		granted, refuse []string
	}{
		"decides about every name":       {refusedKV, OptionalChoice{Decide: true, Allowed: []string{"kv"}}, []string{"kv", "pages"}, []string{"agent", "http"}},
		"nothing ticked":                 {refusedKV, OptionalChoice{Decide: true}, []string{"pages"}, []string{"agent", "http", "kv"}},
		"without the field, no record":   {Grants{}, OptionalChoice{AllowUndecided: true}, []string{"http", "kv", "pages", "agent"}, nil},
		"without the field, one refused": {refusedKV, OptionalChoice{AllowUndecided: true}, []string{"http", "pages", "agent"}, []string{"kv"}},
		"decides nothing":                {refusedKV, OptionalChoice{}, []string{"http", "pages"}, []string{"kv"}},
		"decides nothing, no record":     {Grants{}, OptionalChoice{}, []string{"pages"}, nil},
		"decides nothing, legacy record": {Grants{Legacy: true}, OptionalChoice{}, []string{"http", "kv", "pages"}, nil},
		"legacy record with a refusal":   {Grants{Legacy: true, Refused: []string{"kv"}}, OptionalChoice{}, []string{"http", "pages"}, []string{"kv"}},
	} {
		t.Run(name, func(t *testing.T) {
			record := enableGrants(t, m, tc.prior, tc.choice)
			assertNames(t, "granted", record.Capabilities, tc.granted...)
			assertNames(t, "refused", record.Refused, tc.refuse...)
			if record.Optional != nil {
				t.Errorf("the record carries the declaration's optional list: %v", record.Optional)
			}
			if got := m.CapabilitiesUnder(record).Sorted(); !slices.Equal(got, record.Capabilities) {
				t.Errorf("loaded with %v, recorded %v", got, record.Capabilities)
			}
		})
	}

	if _, err := GrantsForEnable(m, true, Grants{}, OptionalChoice{Decide: true, Allowed: []string{"pages"}}); !errors.Is(err, ErrNotOptional) {
		t.Errorf("allowing what is not optional: err = %v", err)
	}
}

func TestARefusalOutlivesTheVersionThatStoppedAsking(t *testing.T) {
	with := manifestFor(t, declaring(`capabilities = { "pages" }, optional_capabilities = { "agent" }`))
	without := manifestFor(t, declaring(`capabilities = { "pages" }`))
	record := enableGrants(t, with, Grants{}, OptionalChoice{Decide: true})
	record = enableGrants(t, without, record, OptionalChoice{})
	record = enableGrants(t, with, record, OptionalChoice{AllowUndecided: true})
	if with.CapabilitiesUnder(record).Has(CapAgent) {
		t.Error("a refused capability came back with the version that names it again")
	}
}

func TestARefusedCapabilityThatBecomesRequiredIsAWidening(t *testing.T) {
	optional := manifestFor(t, declaring(`capabilities = { "pages" }, optional_capabilities = { "kv" }`))
	required := manifestFor(t, declaring(`capabilities = { "pages", "kv" }`))
	for name, record := range map[string]Grants{
		"refused":              enableGrants(t, optional, Grants{}, OptionalChoice{Decide: true}),
		"refused under legacy": {Legacy: true, Refused: []string{"kv"}},
		"undecided":            enableGrants(t, optional, Grants{}, OptionalChoice{}),
	} {
		assertNames(t, name, CompareGrants(record, required).NewCapabilities, "kv")
	}
	// Approved as required, it is no longer refused.
	approved := enableGrants(t, required, enableGrants(t, optional, Grants{}, OptionalChoice{Decide: true}), OptionalChoice{})
	if len(approved.Refused) != 0 || !approved.covers(CapKV) {
		t.Errorf("approved as required, the record says %+v", approved)
	}
}

func TestAnAllowedCapabilityThatBecomesOptionalStays(t *testing.T) {
	record := enableGrants(t, manifestFor(t, declaring(`capabilities = { "pages", "kv" }`)), Grants{}, OptionalChoice{})
	m := manifestFor(t, declaring(`capabilities = { "pages" }, optional_capabilities = { "kv" }`))
	if !m.CapabilitiesUnder(record).Has(CapKV) {
		t.Error("a capability that was approved as required is withheld as optional")
	}
}

// db:write implies db:read, so a refused db:read is there while db:write is
// allowed. Taking db:write back has to take it too.
func TestARefusedReadGoesWithTheWriteThatImpliedIt(t *testing.T) {
	m := manifestFor(t, declaring(`capabilities = { "pages" }, optional_capabilities = { "db:read", "db:write" }`))
	record := enableGrants(t, m, Grants{}, OptionalChoice{Decide: true, Allowed: []string{"db:write"}})
	states := OptionalCapabilities(m, record)
	if len(states) != 2 || states[0].State != OptionalIncluded || states[1].State != OptionalAllowed {
		t.Fatalf("states = %+v", states)
	}
	record = enableGrants(t, m, record, OptionalChoice{Decide: true})
	if got := m.CapabilitiesUnder(record); got.Has(CapDBRead) || got.Has(CapDBWrite) {
		t.Errorf("after withdrawing db:write the plugin still holds %v", got.Sorted())
	}
}

func TestOptionalStates(t *testing.T) {
	m := manifestFor(t, declaring(`capabilities = { "pages" }, optional_capabilities = { "agent", "kv", "http" }`))
	got := map[string]string{}
	for _, o := range OptionalCapabilities(m, Grants{Capabilities: []string{"pages", "http"}, Refused: []string{"kv"}}) {
		if o.Label == "" {
			t.Errorf("%s has no label", o.Name)
		}
		got[o.Name] = o.State
	}
	want := map[string]string{"agent": OptionalUndecided, "kv": OptionalRefused, "http": OptionalAllowed}
	for name, state := range want {
		if got[name] != state {
			t.Errorf("%s is %q, want %q", name, got[name], state)
		}
	}
}

func TestANewOptionalCapabilityIsListedAndNoWidening(t *testing.T) {
	record := enableGrants(t, manifestFor(t, declaring(`capabilities = { "pages" }`)), Grants{}, OptionalChoice{})
	delta := CompareGrants(record, manifestFor(t, declaring(`capabilities = { "pages" }, optional_capabilities = { "agent" }`)))
	if !delta.Empty() {
		t.Errorf("an optional capability stops the load: %s", delta.Describe())
	}
	assertNames(t, "NewOptional", delta.NewOptional, "agent")
	if !strings.Contains(delta.Describe(), "agent") {
		t.Errorf("the review does not name it: %q", delta.Describe())
	}
}

const agentRequired = `plugin = { name = "asker", version = "1.0", api_version = 1, capabilities = { "pages", "agent" } }
function init() end`

const agentOptional = `plugin = { name = "asker", version = "1.0", api_version = 1, capabilities = { "pages" }, optional_capabilities = { "agent", "kv" } }
function init() if mah.agent then mah.page("with", function() return "" end) end end`

// Neither a legacy record nor none covers "agent". In the required list it stops
// the load, in the optional one it is withheld.
func TestAgentIsNeverGrantedByAnOldConsent(t *testing.T) {
	for name, record := range map[string]*Grants{"no record": nil, "legacy record": {Legacy: true}} {
		t.Run(name, func(t *testing.T) {
			store := newSharedConsentStore()
			if record != nil {
				store.records["asker"] = *record
			}
			dir := t.TempDir()
			writePlugin(t, dir, "asker", agentRequired)
			if _, err := loadWith(t, dir, "asker", store); !errors.Is(err, ErrGrantsChanged) || !strings.Contains(err.Error(), "agent") {
				t.Errorf("required: err = %v, want a refusal that names agent", err)
			}
			if store.writeCount() != 0 {
				t.Error("the refused load wrote a consent record")
			}

			writePlugin(t, dir, "asker", agentOptional)
			pm, err := loadWith(t, dir, "asker", store)
			if err != nil {
				t.Fatalf("optional: %v", err)
			}
			if mahHas(t, pm, "asker", "mah.agent") {
				t.Error("mah.agent is installed without anybody having allowed it")
			}
			if !mahHas(t, pm, "asker", "mah.kv") {
				t.Error("a capability of the time before consent was withheld")
			}
		})
	}
}

func TestALegacyPluginHasNoAgent(t *testing.T) {
	pm := mustEnable(t, t.TempDir(), "legacy", `
plugin = { name = "legacy", version = "1.0" }
function init() end
`)
	if mahHas(t, pm, "legacy", "mah.agent") {
		t.Error("a plugin without a manifest got mah.agent")
	}
	if pm.Plugins()[0].Manifest.Capabilities().Has(CapAgent) {
		t.Error("its manifest claims the capability")
	}
}

func TestARunningManifestAnswersWhatWasGranted(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "part", `
plugin = { name = "part", version = "1.0", api_version = 1, capabilities = { "pages" }, optional_capabilities = { "db:write", "kv" } }
function init() end
`)
	store := newSharedConsentStore()
	store.records["part"] = Grants{APIVersion: 1, Capabilities: []string{"kv", "pages"}, Refused: []string{"db:write"}}
	pm, err := loadWith(t, dir, "part", store)
	if err != nil {
		t.Fatal(err)
	}
	assertNames(t, "running", pm.Plugins()[0].Manifest.Capabilities().Sorted(), "kv", "pages")
	if mahHas(t, pm, "part", "mah.db") || !mahHas(t, pm, "part", "mah.kv") {
		t.Error("the mah table does not match the record")
	}
	// The set is a copy: a caller cannot widen what the next one is told.
	pm.Plugins()[0].Manifest.Capabilities()[CapDBWrite] = struct{}{}
	if pm.Plugins()[0].Manifest.Capabilities().Has(CapDBWrite) {
		t.Error("a caller changed the granted set")
	}
}

func TestTheReviewIsOfTheDeclarationNotOfTheGrants(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "asker", agentOptional)
	store := newSharedConsentStore()
	store.records["asker"] = Grants{APIVersion: 1, Capabilities: []string{"pages"}, Refused: []string{"agent", "kv"}}
	pm, err := loadWith(t, dir, "asker", store)
	if err != nil {
		t.Fatal(err)
	}
	running := GrantsFingerprint(GrantsFromManifest(pm.Plugins()[0].Manifest))
	read := GrantsFingerprint(GrantsFromManifest(pm.GetDiscoveredPlugin("asker").Manifest))
	if running != read {
		t.Error("the fingerprint depends on whether the plugin is running")
	}
}

func TestUnknownOptionalCapabilitiesAreLogged(t *testing.T) {
	out := captureLog(t)
	mustEnable(t, t.TempDir(), "typo", `
plugin = { name = "typo", version = "1.0", api_version = 1, capabilities = { "pages" }, optional_capabilities = { "agnet" } }
function init() end
`)
	if !strings.Contains(out.String(), "typo: optional capabilities not known here: agnet") {
		t.Errorf("the load log does not name the unknown capability:\n%s", out.String())
	}
}
