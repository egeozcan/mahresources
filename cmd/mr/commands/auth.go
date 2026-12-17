package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"strings"

	"github.com/spf13/cobra"

	"mahresources/cmd/mr/client"
	"mahresources/cmd/mr/output"
)

var authExitCodes = map[string]string{"exitCodes": "0 success; 1 error (login failed, network error, or not authenticated)"}

// authWhoamiAnnotations carries whoami's own outputShape beside the shared exit
// codes, rather than widening authExitCodes, which login and logout also use.
var authWhoamiAnnotations = map[string]string{
	"exitCodes":   authExitCodes["exitCodes"],
	"outputShape": "Username, Role, IsAdmin, CanWrite and ScopeGroupId lines; --json emits the full /v1/auth/me object (authEnabled, userId, username, role, scopeGroupId, isAdmin, canWrite, superUser, csrfToken)",
}

// NewAuthCmd builds the `mr auth` command group.
func NewAuthCmd(c *client.Client, opts *output.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:         "auth",
		Short:       "Log in, log out, and inspect the current identity",
		Long:        "Manage CLI authentication against a mahresources server. Logging in mints an API token and stores it so subsequent commands are authenticated automatically.",
		Annotations: authExitCodes,
	}
	cmd.AddCommand(newAuthLoginCmd(c, opts))
	cmd.AddCommand(newAuthLogoutCmd(c))
	cmd.AddCommand(newAuthWhoamiCmd(c, opts))
	return cmd
}

func newAuthLoginCmd(c *client.Client, opts *output.Options) *cobra.Command {
	var username, tokenName string
	var password passwordInput
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Authenticate and store an API token",
		Long:  "Authenticate with a username and password, mint a personal API token, and store it in the credentials file. The server must be running with `-auth`; with authentication disabled every caller is already an implicit administrator with no account of its own, and the mint step answers HTTP 400. The token is written to `$MR_TOKEN_FILE`, or `$XDG_CONFIG_HOME/mahresources/token`, or `~/.config/mahresources/token`, mode 0600 and keyed by the server's origin, so a token stored for one server is never sent to another (a redirect to a different origin is refused). The temporary login session is signed out once the token is minted; the token itself stays valid. Subsequent mr commands read that token automatically; override it any time with the MR_TOKEN environment variable. Without --password, a terminal prompts for the password without echo; --password-stdin reads it from the first line of standard input instead. A --password value is visible in shell history and the process list.",
		Example: strings.Join([]string{
			"  # Log in to the default server (prompts for the password)",
			"  mr auth login --username alice",
			"",
			"  # Log in to a specific server and name the token",
			"  mr --server https://mr.example.com auth login --username alice --name laptop",
			"",
			"  # Log in from a script, reading the password from standard input",
			"  mr auth login --username alice --password-stdin < ~/.config/mr-password",
			"",
			// The doctest runs only in the auth pass: an auth-off server answers the
			// mint step with 400, because it makes every caller a super-user and the
			// own-token handlers refuse those. It redirects MR_TOKEN_FILE first, since
			// `auth login` writes to whatever that points at and the rest of the pass
			// authenticates with the file the harness put there.
			//
			// No `#` lines inside the block: the example parser treats every one as a
			// new label, which silently splits the block and leaves the doctest half
			// of it empty -- and an empty block exits 0, so it passes without running.
			//
			// The trap is cleanup, not an assertion. Every pass of this block mints a
			// real token against a server that may be long-lived, and the account has
			// a -max-user-tokens ceiling (100 by default), so a doctest that only
			// creates walks toward it. The revoke authenticates with the very token it
			// is revoking, which is fine: the request is authenticated before the
			// handler deletes the row.
			//
			// It is a trap rather than two trailing lines because the block runs under
			// `bash -eo pipefail`: a transient failure in the assertion would skip
			// them, leaking a live token and the temp credential file. The trap is
			// armed before the login and resolves the token by the name it was minted
			// under, so no window exists in which a token is on the server and nothing
			// would revoke it. Reading an id captured after the login instead left
			// exactly one: `login` succeeds, the lookup that names the id fails, and
			// `bash -e` exits with $ID still empty.
			//
			// The lookup comes first and the file is removed after it, because the
			// lookup authenticates with that file. Every statement is guarded and the
			// body ends in `return 0`: `set -e` applies inside an EXIT trap too, so an
			// unguarded failure in the lookup would skip the `rm` and would also
			// overwrite the block's own exit status.
			"  # mr-doctest: login mints a token and stores it, skip-on=ephemeral",
			"  export MR_TOKEN_FILE=$(mktemp)",
			"  N=\"doctest-login-$$-$RANDOM\"",
			"  cleanup() {",
			"    LEFTOVER=$(mr token list --json | jq -r --arg n \"$N\" 'map(select(.name == $n)) | .[0].ID // empty') || LEFTOVER=\"\"",
			"    [ -n \"$LEFTOVER\" ] && mr token revoke \"$LEFTOVER\" > /dev/null 2>&1 || true",
			"    rm -f \"$MR_TOKEN_FILE\" || true",
			"    return 0",
			"  }",
			"  trap cleanup EXIT",
			"  printf '%s\\n' \"$MR_DOCTEST_PASSWORD\" | mr auth login --username \"$MR_DOCTEST_USERNAME\" --password-stdin --name \"$N\"",
			"  mr auth whoami --json | jq -e '.isAdmin' > /dev/null",
		}, "\n"),
		Annotations: authExitCodes,
		RunE: func(cmd *cobra.Command, args []string) error {
			if username == "" {
				return fmt.Errorf("--username is required")
			}
			pw, err := password.resolve(cmd, false)
			if err != nil {
				return err
			}
			token, err := loginAndMintToken(c.BaseURL, username, pw, tokenName)
			if err != nil {
				return err
			}
			if err := client.StoreToken(c.BaseURL, token); err != nil {
				return err
			}
			fmt.Println("Logged in. API token stored.")
			return nil
		},
	}
	cmd.Flags().StringVar(&username, "username", "", "Account username")
	addPasswordFlags(cmd, &password, "Account password", false)
	cmd.Flags().StringVar(&tokenName, "name", "mr cli", "Label for the minted API token")
	return cmd
}

func newAuthLogoutCmd(c *client.Client) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Remove the stored API token",
		Long:  "Delete the locally stored API token for the current --server so this machine is no longer authenticated to it. Tokens stored for other servers are left intact. It does not affect MR_TOKEN; while that is set it overrides the stored credential and the CLI stays authenticated. This does not revoke the token on the server; use `mr token revoke` to invalidate it everywhere.",
		Example: strings.Join([]string{
			"  # Forget the stored credentials for the current server",
			"  mr auth logout",
			"",
			"  # Logout is safe to run even when not logged in",
			"  mr auth logout",
			"",
			"  # mr-doctest: clearing this server's credential is safe when none is stored",
			"  MR_TOKEN_FILE=$(mktemp) mr auth logout",
		}, "\n"),
		Annotations: authExitCodes,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := client.ClearToken(c.BaseURL); err != nil {
				return err
			}
			fmt.Println("Logged out (local token cleared).")
			return nil
		},
	}
}

func newAuthWhoamiCmd(c *client.Client, opts *output.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the authenticated principal",
		Long:  "Print the identity and capabilities the server associates with the current credentials. Useful to confirm a token works and which role it has.",
		Example: strings.Join([]string{
			"  # Show the current identity",
			"  mr auth whoami",
			"",
			"  # As raw JSON",
			"  mr auth whoami --json",
			"",
			"  # mr-doctest: whoami reports an administrator in either auth mode",
			"  mr auth whoami --json | jq -e '.isAdmin and .canWrite and (.username | length > 0)' > /dev/null",
		}, "\n"),
		Annotations: authWhoamiAnnotations,
		RunE: func(cmd *cobra.Command, args []string) error {
			var me map[string]any
			if err := c.Get("/v1/auth/me", nil, &me); err != nil {
				return err
			}
			raw, _ := json.Marshal(me)
			output.PrintSingle(*opts, []output.KeyValue{
				{Key: "Username", Value: fmt.Sprintf("%v", me["username"])},
				{Key: "Role", Value: fmt.Sprintf("%v", me["role"])},
				{Key: "IsAdmin", Value: fmt.Sprintf("%v", me["isAdmin"])},
				{Key: "CanWrite", Value: fmt.Sprintf("%v", me["canWrite"])},
				{Key: "ScopeGroupId", Value: fmt.Sprintf("%v", me["scopeGroupId"])},
			}, raw)
			return nil
		},
	}
}

// loginAndMintToken performs a cookie-based login then mints an API token using
// that session. It is self-contained (its own cookie jar) so it works before any
// token is stored.
func loginAndMintToken(baseURL, username, password, name string) (string, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return "", err
	}
	base := strings.TrimRight(baseURL, "/")
	hc := &http.Client{Jar: jar, CheckRedirect: client.SameOriginRedirectPolicy(base)}

	loginBody, _ := json.Marshal(map[string]string{"username": username, "password": password})
	resp, err := hc.Post(base+"/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("login failed: HTTP %d", resp.StatusCode)
	}

	// Minting a token is a state-changing, cookie-authenticated request, so when
	// the server has auth enabled it requires the session's CSRF token. Read it
	// from /v1/auth/me (which echoes csrfToken for the current session) and send
	// it as the X-CSRF-Token header. With auth disabled the token is empty and
	// the header is simply ignored.
	// Best-effort: sign the temporary cookie session out on every exit path.
	var csrfToken string
	defer func() { logoutSession(hc, base, csrfToken) }()
	csrfToken, err = fetchCSRFToken(hc, base)
	if err != nil {
		return "", err
	}

	if name == "" {
		name = "mr cli"
	}
	mintBody, _ := json.Marshal(map[string]string{"name": name})
	mintReq, err := http.NewRequest(http.MethodPost, base+"/v1/account/tokens", bytes.NewReader(mintBody))
	if err != nil {
		return "", err
	}
	mintReq.Header.Set("Content-Type", "application/json")
	if csrfToken != "" {
		mintReq.Header.Set("X-CSRF-Token", csrfToken)
	}
	resp2, err := hc.Do(mintReq)
	if err != nil {
		return "", err
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		return "", fmt.Errorf("could not mint API token: HTTP %d", resp2.StatusCode)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", fmt.Errorf("server did not return a token")
	}
	return out.Token, nil
}

// logoutSession signs the temporary login session out. Best-effort: every
// error is ignored and it never affects the minted token.
func logoutSession(hc *http.Client, base, csrf string) {
	req, err := http.NewRequest(http.MethodPost, base+"/v1/auth/logout", nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "application/json")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	if resp, err := hc.Do(req); err == nil {
		resp.Body.Close()
	}
}

// fetchCSRFToken reads the current session's CSRF token from /v1/auth/me using
// the (cookie-bearing) http client. Returns "" when the server has auth disabled
// (no token is issued), which is not an error.
func fetchCSRFToken(hc *http.Client, base string) (string, error) {
	resp, err := hc.Get(base + "/v1/auth/me")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("could not read session info: HTTP %d", resp.StatusCode)
	}
	var me struct {
		CsrfToken string `json:"csrfToken"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		return "", err
	}
	return me.CsrfToken, nil
}
