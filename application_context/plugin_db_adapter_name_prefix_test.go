//go:build json1 && fts5

package application_context

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/plugin_system"
)

func seedPluginAdapterResource(t *testing.T, ctx *MahresourcesContext, name string, ownerID *uint) *models.Resource {
	t.Helper()
	res := &models.Resource{
		Name:     name,
		Hash:     fmt.Sprintf("hash-%s-%p", name, ownerID),
		Location: fmt.Sprintf("loc-%s-%p", name, ownerID),
		OwnerId:  ownerID,
	}
	require.NoError(t, ctx.db.Create(res).Error)
	return res
}

func pluginAdapterResourceNames(rows []map[string]any) []string {
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		if s, ok := r["name"].(string); ok {
			names = append(names, s)
		}
	}
	slices.Sort(names)
	return names
}

func TestPluginDBAdapterNamePrefix_QueryAndCount(t *testing.T) {
	ctx := createTestContext(t)
	adapter := &pluginDBAdapter{ctx: ctx}

	seedPluginAdapterResource(t, ctx, "/foo/bar/a.jpg", nil)
	seedPluginAdapterResource(t, ctx, "/foo/bar/sub/b.jpg", nil)
	seedPluginAdapterResource(t, ctx, "/foo/bar0/c.jpg", nil)
	seedPluginAdapterResource(t, ctx, "/foo/baz/d.jpg", nil)
	seedPluginAdapterResource(t, ctx, "/FOO/bar/e.jpg", nil)
	seedPluginAdapterResource(t, ctx, "/foo/100%_a/f.jpg", nil)
	seedPluginAdapterResource(t, ctx, "/foo/1000Xa/g.jpg", nil)
	seedPluginAdapterResource(t, ctx, "plain.jpg", nil)

	// Exact prefix matches only children under /foo/bar/, excluding sibling
	// prefixes (/foo/bar0/, /foo/baz/) and different case (/FOO/bar/).
	rows, err := adapter.QueryResources(map[string]any{
		"name_prefix": "/foo/bar/",
		"limit":       float64(50),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"/foo/bar/a.jpg", "/foo/bar/sub/b.jpg"}, pluginAdapterResourceNames(rows))

	count, err := adapter.CountResources(map[string]any{
		"name_prefix": "/foo/bar/",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	// Exact-case matching selects only /FOO/bar/e.jpg.
	upperRows, err := adapter.QueryResources(map[string]any{
		"name_prefix": "/FOO/bar/",
		"limit":       float64(50),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"/FOO/bar/e.jpg"}, pluginAdapterResourceNames(upperRows))

	upperCount, err := adapter.CountResources(map[string]any{
		"name_prefix": "/FOO/bar/",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), upperCount)

	// SQL wildcards (% and _) in name_prefix match literally, excluding /foo/1000Xa/g.jpg.
	wildcardRows, err := adapter.QueryResources(map[string]any{
		"name_prefix": "/foo/100%_a/",
		"limit":       float64(50),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"/foo/100%_a/f.jpg"}, pluginAdapterResourceNames(wildcardRows))

	wildcardCount, err := adapter.CountResources(map[string]any{
		"name_prefix": "/foo/100%_a/",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), wildcardCount)

	// Non-matching prefix returns empty results and zero count.
	noneRows, err := adapter.QueryResources(map[string]any{
		"name_prefix": "/nonexistent/",
		"limit":       float64(50),
	})
	require.NoError(t, err)
	assert.Empty(t, noneRows)

	noneCount, err := adapter.CountResources(map[string]any{
		"name_prefix": "/nonexistent/",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(0), noneCount)
}

func TestPluginDBAdapterNamePrefix_RespectsGroupSubtreeScope(t *testing.T) {
	ctx := createTestContext(t)
	require.NoError(t, ctx.db.AutoMigrate(&models.User{}, &models.Session{}, &models.ApiToken{}))
	adapter := &pluginDBAdapter{ctx: ctx}

	allowedParent := &models.Group{Name: "allowed-parent"}
	require.NoError(t, ctx.db.Create(allowedParent).Error)

	allowedChild := &models.Group{Name: "allowed-child", OwnerId: &allowedParent.ID}
	require.NoError(t, ctx.db.Create(allowedChild).Error)

	outsideGroup := &models.Group{Name: "outside"}
	require.NoError(t, ctx.db.Create(outsideGroup).Error)

	seedPluginAdapterResource(t, ctx, "/shared/dir/parent.jpg", &allowedParent.ID)
	seedPluginAdapterResource(t, ctx, "/shared/dir/child.jpg", &allowedChild.ID)
	seedPluginAdapterResource(t, ctx, "/shared/dir/outside.jpg", &outsideGroup.ID)
	seedPluginAdapterResource(t, ctx, "/shared/other/parent.jpg", &allowedParent.ID)

	user, err := ctx.CreateUser(&UserInput{
		Username:     "scoped-name-prefix-user",
		Password:     "password1",
		Role:         models.RoleUser,
		ScopeGroupId: &allowedParent.ID,
	})
	require.NoError(t, err)

	// Verify both BindInvocation (the plugin runtime entry point) and direct
	// WithPrincipal confine name_prefix queries and counts to the user's subtree.
	boundQuerier, _ := adapter.BindInvocation(&plugin_system.Invocation{ActorUserID: user.ID})
	scopedDirect := &pluginDBAdapter{ctx: ctx.WithPrincipal(auth.FromUser(user))}

	for _, tc := range []struct {
		name    string
		querier plugin_system.EntityQuerier
	}{
		{"bound_invocation", boundQuerier},
		{"direct_principal", scopedDirect},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := tc.querier.QueryResources(map[string]any{
				"name_prefix": "/shared/dir/",
				"limit":       float64(50),
			})
			require.NoError(t, err)
			assert.Equal(t, []string{"/shared/dir/child.jpg", "/shared/dir/parent.jpg"}, pluginAdapterResourceNames(rows))

			count, err := tc.querier.CountResources(map[string]any{
				"name_prefix": "/shared/dir/",
			})
			require.NoError(t, err)
			assert.Equal(t, int64(2), count)
		})
	}
}
