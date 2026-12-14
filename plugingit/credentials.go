package plugingit

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// DefaultTokenUser is the user name sent with a token when none is given.
// GitHub accepts it with a token; a host that checks the name needs user:token.
const DefaultTokenUser = "x-access-token"

// Credential is an access token the operator configured for one host. It is
// offered only to https://<Host> and only when that server asks for
// credentials. It never prints its token.
type Credential struct {
	// Host is a lowercase host name with an optional :port.
	Host     string
	Username string
	Token    string
}

// String names the credential without its token.
func (c Credential) String() string { return c.Username + "@" + c.Host }

// GoString keeps %#v from printing the token.
func (c Credential) GoString() string {
	return fmt.Sprintf("plugingit.Credential{Host: %q, Username: %q, Token: <redacted>}", c.Host, c.Username)
}

var credentialHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:([0-9]{1,5}))?$`)

// ParseCredentials reads the operator's comma-separated host=token or
// host=user:token entries. Errors name the entry by its position and host,
// never by its token.
func ParseCredentials(spec string) ([]Credential, error) {
	if strings.TrimSpace(spec) == "" {
		return nil, nil
	}
	var out []Credential
	seen := map[string]bool{}
	for i, entry := range strings.Split(spec, ",") {
		n := i + 1
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil, fmt.Errorf("plugin git token entry %d: empty entry", n)
		}
		host, secret, ok := strings.Cut(entry, "=")
		if !ok {
			return nil, fmt.Errorf("plugin git token entry %d: expected host=token or host=user:token", n)
		}
		host = strings.ToLower(strings.TrimSpace(host))
		m := credentialHost.FindStringSubmatch(host)
		if m == nil {
			return nil, fmt.Errorf("plugin git token entry %d: host must be a host name with an optional port, without a scheme or path", n)
		}
		if m[3] != "" {
			port, _ := strconv.Atoi(m[3])
			if port < 1 || port > 65535 {
				return nil, fmt.Errorf("plugin git token entry %d: host %q has an invalid port", n, host)
			}
			// Git treats host, host:443 and host:0443 as one https origin.
			host = strings.TrimSuffix(host, ":"+m[3])
			if port != 443 {
				host += ":" + strconv.Itoa(port)
			}
		}
		if seen[host] {
			return nil, fmt.Errorf("plugin git token entry %d: host %q is given twice", n, host)
		}
		seen[host] = true
		user, token := DefaultTokenUser, secret
		if u, t, hasUser := strings.Cut(secret, ":"); hasUser {
			user, token = u, t
			if user == "" {
				return nil, fmt.Errorf("plugin git token entry %d (%s): empty user name", n, host)
			}
		}
		if token == "" {
			return nil, fmt.Errorf("plugin git token entry %d (%s): empty token", n, host)
		}
		for _, r := range user + token {
			if r == ' ' || r == '\t' {
				return nil, fmt.Errorf("plugin git token entry %d (%s): user name or token contains whitespace", n, host)
			}
			if r < 0x20 || r == 0x7f {
				return nil, fmt.Errorf("plugin git token entry %d (%s): user name or token contains a control character", n, host)
			}
		}
		out = append(out, Credential{Host: host, Username: user, Token: token})
	}
	return out, nil
}

// WithCredentials returns a copy of c that answers https://<host> credential
// requests with the given tokens.
func (c *Client) WithCredentials(creds []Credential) *Client {
	cp := *c
	cp.creds = append([]Credential(nil), creds...)
	return &cp
}

// credentialArgs configures one git credential helper per token, scoped to
// https://<host>. The helper reads the user name and token from environment
// variables set only for git (credentialEnv), so the token is never in a
// process's arguments. Git asks a helper only after the server it is talking
// to answers 401, and matches credential.<url> against that server, so a
// redirect to another host is never answered with this host's token.
//
// Before them, an empty credential.helper clears every helper configured
// earlier: git older than 2.32 ignores GIT_CONFIG_GLOBAL and would otherwise
// hand a working token to a "store" helper in the account's ~/.gitconfig.
// Redirects are off for a host with a token, so an authenticated request is
// never repeated elsewhere, whatever the libcurl version does with the
// credentials it holds.
func (c *Client) credentialArgs() []string {
	if len(c.creds) == 0 {
		return nil
	}
	args := []string{"-c", "credential.helper="}
	for i, cr := range c.creds {
		helper := fmt.Sprintf(`!f() { test "$1" = get || exit 0; printf 'username=%%s\npassword=%%s\n' "$MAH_PLUGIN_GIT_USER_%d" "$MAH_PLUGIN_GIT_TOKEN_%d"; }; f`, i, i)
		// Older git compares the host literally, so a URL that spells out
		// :443 needs its own entry; current git matches either way.
		origins := []string{cr.Host}
		if !strings.Contains(cr.Host, ":") {
			origins = append(origins, cr.Host+":443")
		}
		for _, o := range origins {
			args = append(args,
				"-c", "credential.https://"+o+".helper="+helper,
				"-c", "http.https://"+o+".followRedirects=false",
			)
		}
	}
	return args
}

// forURL returns a copy of c that carries only the token for repoURL's own
// https origin, or none. A git call therefore never holds another host's
// token, so a redirect from a host without a token into one with a token is
// not answered, and the redirect rule set for that host applies to the URL
// git was given.
func (c *Client) forURL(repoURL string) *Client {
	if len(c.creds) == 0 {
		return c
	}
	cp := *c
	cp.creds = nil
	u, err := url.Parse(repoURL)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return &cp
	}
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err == nil && n != 443 {
			host += ":" + strconv.Itoa(n)
		}
	}
	for _, cr := range c.creds {
		if cr.Host == host {
			cp.creds = []Credential{cr}
			break
		}
	}
	return &cp
}

// redact removes every configured token, raw or in a Basic authorization
// value, from git's diagnostics, which end up in errors that are stored and
// shown on the manage page.
func (c *Client) redact(msg string) string {
	for _, cr := range c.creds {
		for _, secret := range []string{base64.StdEncoding.EncodeToString([]byte(cr.Username + ":" + cr.Token)), cr.Token} {
			msg = strings.ReplaceAll(msg, secret, "[redacted]")
			// Stderr is capped, so a secret can be cut off at the end.
			for k := len(secret) - 1; k >= 4; k-- {
				if strings.HasSuffix(msg, secret[:k]) {
					msg = msg[:len(msg)-k] + "[redacted]"
					break
				}
			}
		}
	}
	return msg
}

func (c *Client) credentialEnv() []string {
	var env []string
	for i, cr := range c.creds {
		env = append(env,
			fmt.Sprintf("MAH_PLUGIN_GIT_USER_%d=%s", i, cr.Username),
			fmt.Sprintf("MAH_PLUGIN_GIT_TOKEN_%d=%s", i, cr.Token),
		)
	}
	return env
}
