package application_context

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/plugin_system"
)

// Links. An address can carry out what the assistant has read, so each one is shown to
// the person in full before it is loaded, unless they decided about its domain in this
// chat. What comes back is a file of the chat and material like any other.

// AssistantLink is a link that the assistant wants to load.
type AssistantLink struct {
	URL    string `json:"url"`
	Reason string `json:"reason,omitempty"`
}

const (
	assistantMaxLink     = 4000
	assistantLinkTimeout = 45 * time.Second
)

func (d *assistantDesk) linkTool() assistantTool {
	return assistantTool{ToolSpec{"load_url", "Load a web page, a picture, a PDF or a text from the internet. The person sees the address and allows or denies it, or has done so for its whole domain. " +
		"Load only what their request needs, and put nothing into an address that you read in this chat unless they ask for that.", assistantParameters([]string{"url"}, map[string]any{
		"url":    assistantText("The whole address, with https://."),
		"reason": assistantText("What you need it for, in a few words for the person."),
	})}, assistantRun(d.loadURL)}
}

func (d *assistantDesk) loadURL(ctx context.Context, in AssistantLink) (assistantAnswer, error) {
	address, domain, err := assistantAddressOf(in.URL)
	if err != nil {
		return assistantAnswer{}, err
	}
	switch rule, found := assistantDomainRules(d.transcript.Requests)[domain]; {
	case found && !rule:
		return assistantAnswer{}, refuseAssistant("The person allows no links to %s in this chat.", domain)
	case found:
		file, err := d.person.loadAssistantLink(ctx, d.transcript.Chat.ID, address)
		if err != nil {
			return assistantAnswer{}, err
		}
		return assistantAnswer{Label: "Loaded " + address, Text: assistantLoaded, Files: []uint{file.ID}}, nil
	}
	answer, err := assistantCard(models.AssistantRequestURL, AssistantLink{URL: address, Reason: clipToolText(strings.TrimSpace(in.Reason), 500)})
	if err != nil {
		return assistantAnswer{}, err
	}
	answer.Card.Domain = domain
	return answer, nil
}

const assistantLoaded = "It was loaded and follows."

// assistantAddressOf checks an address and writes it as it will be used, with the host
// in the form that cannot be mistaken for another one. domain is the part of the host
// that somebody registered: a decision about it holds for all below it.
func assistantAddressOf(raw string) (address, domain string, err error) {
	u, parseErr := url.Parse(strings.TrimSpace(raw))
	if parseErr != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return "", "", refuseAssistant("This is no address of a web page. It must begin with https:// or http://.")
	}
	if u.User != nil {
		return "", "", refuseAssistant("An address with a user name or password in it is not loaded.")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if net.ParseIP(host) == nil {
		if host, err = idna.Lookup.ToASCII(host); err != nil {
			return "", "", refuseAssistant("The host of this address is not valid.")
		}
		domain = host
		if registered, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
			domain = registered
		}
	} else {
		domain = host
	}
	port := u.Port()
	if u.Host = host; strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	}
	if port != "" {
		u.Host += ":" + port
	}
	u.Fragment, u.RawFragment = "", ""
	if address = u.String(); len(address) > assistantMaxLink {
		return "", "", refuseAssistant("This address is too long.")
	}
	return address, domain, nil
}

// assistantDomainRules are the decisions that hold for a whole domain in this chat: true
// allows it. takeAssistantDecision keeps it at one of each.
func assistantDomainRules(requests []models.AssistantRequest) map[string]bool {
	rules := map[string]bool{}
	for _, r := range requests {
		if r.Kind == models.AssistantRequestURL && r.DomainWide {
			switch r.Status {
			case models.AssistantRequestAllowed:
				rules[r.Domain] = true
			case models.AssistantRequestDenied:
				rules[r.Domain] = false
			}
		}
	}
	return rules
}

// ForgetAssistantDomain takes back what was decided for a whole domain.
func (ctx *MahresourcesContext) ForgetAssistantDomain(chatID uint, domain string) error {
	if _, err := ctx.AssistantChat(chatID); err != nil {
		return err
	}
	return forgetAssistantDomain(ctx.db, chatID, domain)
}

func forgetAssistantDomain(db *gorm.DB, chatID uint, domain string) error {
	return db.Model(&models.AssistantRequest{}).Where("chat_id = ? AND domain = ? AND domain_wide", chatID, domain).Update("domain_wide", false).Error
}

// applyAssistantLink loads a link that the person allowed. That it cannot be loaded is
// an answer too: it is not their decision that failed.
func (ctx *MahresourcesContext) applyAssistantLink(chatID uint, link AssistantLink) (assistantDone, error) {
	file, err := ctx.loadAssistantLink(ctx.callerContext(), chatID, link.URL)
	var refusal assistantRefusal
	var problem *PluginAgentProblem
	switch {
	case errors.As(err, &refusal), errors.As(err, &problem):
		return assistantDone{AssistantResult: AssistantResult{Notice: err.Error()}, Outcome: "The person allowed this. " + err.Error()}, nil
	case err != nil:
		return assistantDone{}, err
	}
	return assistantDone{AssistantResult: AssistantResult{Files: []uint{file.ID}}, Outcome: "The person allowed this. " + assistantLoaded}, nil
}

// assistantElsewhere stops at a redirect to another domain, which was not allowed.
type assistantElsewhere struct{ to string }

func (assistantElsewhere) Error() string { return "redirected to another domain" }

// loadAssistantLink loads an address and keeps what came as a file of the chat.
func (ctx *MahresourcesContext) loadAssistantLink(parent context.Context, chatID uint, address string) (*models.AssistantFile, error) {
	_, domain, err := assistantAddressOf(address)
	if err != nil {
		return nil, err
	}
	parent, cancel := context.WithTimeout(parent, assistantLinkTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(parent, http.MethodGet, address, nil)
	if err != nil {
		return nil, refuseAssistant("This address cannot be used.")
	}
	req.Header.Set("User-Agent", ctx.RemoteUserAgent())
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/pdf;q=0.9,image/*;q=0.9,text/*;q=0.9,*/*;q=0.5")

	// As for every address that a user hands in, the policy keeps the server away from
	// private networks, also after a redirect and whatever a name resolves to.
	client := plugin_system.ApplyEgressPolicy(&http.Client{
		Transport: &http.Transport{TLSHandshakeTimeout: 15 * time.Second, DisableKeepAlives: true, ForceAttemptHTTP2: true},
	}, ctx.hostFetchPolicy, 15*time.Second)
	policed := client.CheckRedirect
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		next, nextDomain, err := assistantAddressOf(r.URL.String())
		if err != nil {
			return err
		}
		if nextDomain != domain {
			return assistantElsewhere{to: next}
		}
		r.Header.Del("Referer")
		return policed(r, via)
	}
	host := req.URL.Host
	resp, err := client.Do(req)
	if err != nil {
		return nil, ctx.assistantLinkFailure(parent, host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, refuseAssistant("%s answered with the status %d instead of a page.", host, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, pluginAgentMaxUploadBytes+1))
	if err != nil {
		return nil, ctx.assistantLinkFailure(parent, host, err)
	}
	if len(data) > pluginAgentMaxUploadBytes {
		return nil, refuseAssistant("What is there is larger than %d MB.", pluginAgentMaxUploadBytes>>20)
	}
	ctx.Logger().Info(models.LogActionSystem, "assistant", &chatID, "", "Loaded a link for a chat with an AI", map[string]any{"host": host, "bytes": len(data)})
	file, err := readAssistantPage(parent, resp.Request.URL, resp.Header.Get("Content-Type"), data)
	if err != nil {
		return nil, err
	}
	return ctx.keepAssistantFile(ctx.db, file, data, models.AssistantFile{ChatID: chatID, URL: address})
}

// assistantLinkFailure says in general terms why nothing was loaded. Which address a name
// stands for is for the log only.
func (ctx *MahresourcesContext) assistantLinkFailure(parent context.Context, host string, err error) error {
	var elsewhere assistantElsewhere
	if errors.As(err, &elsewhere) {
		return refuseAssistant("%s sends on to another domain, which is not allowed by this. If you need it, ask for %s", host, elsewhere.to)
	}
	if errors.Is(context.Cause(parent), errAssistantStopped) {
		return err
	}
	log.Printf("assistant: a link to %s failed: %s", host, classifyICSFetchFailure(err))
	if _, blocked := plugin_system.HostFetchRefusal(err); blocked {
		return refuseAssistant("This server may not load anything from %s.", host)
	}
	if classifyICSFetchFailure(err) == "timeout" {
		return refuseAssistant("%s did not answer in time.", host)
	}
	return refuseAssistant("%s could not be reached.", host)
}

// readAssistantPage makes a file of what an address answered: a page as its text, and
// pictures, PDFs and texts as they are.
func readAssistantPage(ctx context.Context, from *url.URL, contentType string, data []byte) (*PluginAgentFile, error) {
	name := from.Host + from.Path
	page := strings.Contains(strings.ToLower(contentType), "html") || strings.HasPrefix(http.DetectContentType(data), "text/html")
	size := int64(len(data))
	if page || !utf8.Valid(data) && strings.HasPrefix(strings.ToLower(contentType), "text/") {
		reader, err := charset.NewReader(strings.NewReader(string(data)), contentType)
		if err != nil {
			return nil, refuseAssistant("The text at %s cannot be read.", from.Host)
		}
		if data, err = io.ReadAll(reader); err != nil {
			return nil, refuseAssistant("The text at %s cannot be read.", from.Host)
		}
	}
	if page {
		title, text := assistantPageText(from, string(data), pluginAgentMaxTextBytes)
		if title != "" {
			name = title
		}
		if text == "" {
			return nil, refuseAssistant("The page at %s has no text. It may be made by scripts, which do not run here.", from.Host)
		}
		data = []byte(text)
	}
	file, err := PreparePluginAgentFile(ctx, "", clipToolText(name, 200), data)
	if err != nil {
		return nil, err
	}
	file.Size = size
	return file, nil
}

// assistantBlockElements begin a line in the text of a page, and say what is in front
// of it.
var assistantBlockElements = map[string]string{
	"address": "", "article": "", "aside": "", "blockquote": "> ", "br": "", "dd": "", "div": "", "dl": "", "dt": "",
	"figcaption": "", "figure": "", "footer": "", "form": "", "h1": "# ", "h2": "## ", "h3": "### ", "h4": "#### ", "h5": "##### ", "h6": "###### ",
	"header": "", "hr": "", "li": "- ", "main": "", "nav": "", "ol": "", "option": "", "p": "", "pre": "", "section": "", "table": "", "tr": "", "ul": "",
}

// assistantSilentElements have a body that is not read.
var assistantSilentElements = map[string]bool{"script": true, "style": true, "template": true, "svg": true, "noscript": true, "iframe": true, "textarea": true, "select": true}

// assistantPageText is a page as plain text, with its headings, lists, links and the
// pictures that say what they show. It reads the page from front to back once, so that
// no nesting however deep costs more.
func assistantPageText(from *url.URL, source string, limit int) (title, text string) {
	var out, heading strings.Builder
	resolve := func(ref string) string {
		target, err := from.Parse(strings.TrimSpace(ref))
		if err != nil || target.Scheme != "http" && target.Scheme != "https" || len(target.String()) > 500 {
			return ""
		}
		return target.String()
	}
	// space parts two words that the page parts, whatever elements stand between them.
	space := func() {
		if tail := out.String(); tail != "" && !strings.HasSuffix(tail, " ") && !strings.HasSuffix(tail, "\n") {
			out.WriteByte(' ')
		}
	}
	write := func(s string) {
		if strings.TrimLeftFunc(s, unicode.IsSpace) != s {
			space()
		}
		if words := strings.Join(strings.Fields(s), " "); words != "" {
			out.WriteString(words)
			if strings.TrimRightFunc(s, unicode.IsSpace) != s {
				out.WriteByte(' ')
			}
		}
	}
	// begin starts a line, unless the one that is there has only its mark.
	begin := func(mark string) {
		tail := out.String()
		line := tail[strings.LastIndexByte(tail, '\n')+1:]
		if strings.Trim(line, "#-> ") != "" || mark != "" && line != "" {
			out.WriteByte('\n')
		}
		out.WriteString(mark)
	}
	silent, silence, inTitle := "", 0, false
	link, linkAt := "", 0
	z := html.NewTokenizer(strings.NewReader(source))
	for out.Len() < limit {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		token := z.Token()
		opening := kind == html.StartTagToken || kind == html.SelfClosingTagToken
		if silent != "" {
			if token.Data == silent && kind == html.StartTagToken {
				silence++
			} else if token.Data == silent && kind == html.EndTagToken {
				if silence--; silence == 0 {
					silent = ""
				}
			}
			continue
		}
		attribute := func(name string) string {
			for _, a := range token.Attr {
				if a.Key == name {
					return a.Val
				}
			}
			return ""
		}
		mark, block := assistantBlockElements[token.Data]
		switch {
		case kind == html.TextToken && inTitle:
			heading.WriteString(token.Data)
		case kind == html.TextToken:
			write(token.Data)
		case !opening && kind != html.EndTagToken:
		case token.Data == "title":
			inTitle = kind == html.StartTagToken && heading.Len() == 0
		case kind == html.StartTagToken && assistantSilentElements[token.Data]:
			silent, silence = token.Data, 1
		case token.Data == "a":
			if link != "" && strings.TrimSpace(out.String()[linkAt:]) != "" {
				out.WriteString(" <" + link + ">")
			}
			if link = ""; opening {
				link, linkAt = resolve(attribute("href")), out.Len()
			}
		case token.Data == "img" && opening:
			if alt, src := strings.Join(strings.Fields(attribute("alt")), " "), resolve(attribute("src")); alt != "" {
				write(" [picture: " + alt)
				if src != "" {
					out.WriteString(" <" + src + ">")
				}
				out.WriteString("] ")
			}
		case (token.Data == "td" || token.Data == "th") && !opening:
			out.WriteString(" | ")
		case block && opening:
			begin(mark)
		case block:
			begin("")
		}
	}
	var lines []string
	for _, line := range strings.Split(out.String(), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && strings.Trim(line, "#->| ") != "" {
			lines = append(lines, line)
		}
	}
	text = strings.Join(lines, "\n")
	if cut := clipToolText(text, limit-100); cut != text {
		text = cut + "\n(The page goes on. The rest was left out.)"
	}
	return strings.Join(strings.Fields(heading.String()), " "), text
}
