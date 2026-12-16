package application_context

import (
	"testing"

	"github.com/stretchr/testify/require"

	"mahresources/models/block_types"
	"mahresources/plugin_system"
)

// With authentication on, a context that carries no principal has no claim a
// plugin's reach can be checked against, so a plugin block type is refused
// rather than waved through. With authentication off a missing principal is the
// documented system case and every type is reachable. Built-in types never
// depend on a plugin and are always reachable (#161).
func TestPluginBlockTypeReachableFailsClosedWithoutAPrincipalUnderAuth(t *testing.T) {
	ctx := newPluginCommandStoreTestContext(t)
	pluginType := &plugin_system.PluginBlockType{PluginName: "closed", TypeName: "plugin:closed:widget"}
	builtin := block_types.GetBlockType("text")
	require.NotNil(t, builtin)

	ctx.Config.AuthEnabled = false
	require.True(t, ctx.pluginBlockTypeReachable(pluginType), "auth off, no principal")
	require.True(t, ctx.pluginBlockTypeReachable(builtin), "auth off, built-in")

	ctx.Config.AuthEnabled = true
	require.False(t, ctx.pluginBlockTypeReachable(pluginType), "auth on, no principal: a plugin type must be refused")
	require.True(t, ctx.pluginBlockTypeReachable(builtin), "auth on, no principal: a built-in type stays reachable")
}
