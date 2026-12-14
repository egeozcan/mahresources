package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// testCaller is a caller for a request to host, with the given share facts.
func testCaller(host string, facts ShareFacts) *caller {
	r := httptest.NewRequest(http.MethodPost, "http://"+host+"/mcp", nil)
	r.Host = host
	return &caller{h: &Handler{opts: Options{Share: func() ShareFacts { return facts }}}, r: r}
}

func resultTextOf(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}
