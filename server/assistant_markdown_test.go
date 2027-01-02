package server

import (
	"strings"
	"testing"
)

func TestAssistantHTML(t *testing.T) {
	out := func(href, text string) string {
		return `<a href="` + href + `" target="_blank" rel="noopener noreferrer">` + text + `</a>`
	}
	host := func(name string) string { return `<span class="assistant-link-host"> (` + name + `)</span>` }
	for markdown, want := range map[string]string{
		"**Bold**\nnext":                                                "<p><strong>Bold</strong><br/>\nnext</p>\n",
		"[Lasagne](/note?id=12)":                                        `<p><a href="/note?id=12">Lasagne</a></p>` + "\n",
		"[here](https://Evil.example/?q=1)":                             "<p>" + out("https://Evil.example/?q=1", "here"+host("evil.example")) + "</p>\n",
		"https://example.com/a":                                         "<p>" + out("https://example.com/a", "https://example.com/a") + "</p>\n",
		"www.example.com/a":                                             "<p>" + out("http://www.example.com/a", "www.example.com/a") + "</p>\n",
		"[bank.example?evil.example](https://evil.example/)":            "<p>" + out("https://evil.example/", "bank.example?evil.example"+host("evil.example")) + "</p>\n",
		"[https://evil.example.bank.example](https://evil.example/)":    "<p>" + out("https://evil.example/", "https://evil.example.bank.example"+host("evil.example")) + "</p>\n",
		"[https://evil.example is bank.example](https://evil.example/)": "<p>" + out("https://evil.example/", "https://evil.example is bank.example"+host("evil.example")) + "</p>\n",
		"![a dish](https://evil.example/p.png?secret)":                  "<p>" + out("https://evil.example/p.png?secret", "Picture: a dish"+host("evil.example")) + "</p>\n",
		"![a dish](/v1/resource/preview?id=1)":                          `<p><a href="/v1/resource/preview?id=1">Picture: a dish</a></p>` + "\n",
		"[![x](//evil.example/a)](/note?id=1)":                          `<p><a href="/note?id=1">Picture: x</a></p>` + "\n",
		"[x](//evil.example/a)":                                         "<p>" + out("https://evil.example/a", "x"+host("evil.example")) + "</p>\n",
		`[x](/\evil.example)`:                                           `<p><a href="/%5Cevil.example">x</a></p>` + "\n",
		"[x](https:/evil.example)":                                      "<p>" + out("https://evil.example", "x"+host("evil.example")) + "</p>\n",
		"[x](https://good.example@evil.example/)":                       "<p><a>x</a></p>\n",
		"[x](javascript:alert(1))":                                      "<p><a>x</a></p>\n",
		"[x](https://ex\u0430mple.com/)":                                "<p>" + out("https://ex%D0%B0mple.com/", "x"+host("xn--exmple-4nf.com")) + "</p>\n",
		"a <img src=x onerror=alert(1)> b":                              "<p>a &lt;img src=x onerror=alert(1)&gt; b</p>\n",
		"<div onclick=\"x\">\nhi\n</div>":                               "<pre><code>&lt;div onclick=&#34;x&#34;&gt;\nhi\n&lt;/div&gt;</code></pre>\n",
		"| a | b |\n|---|--:|\n| 1 | 2 |":                               "<table>\n<thead>\n<tr>\n<th>a</th>\n<th style=\"text-align:right\">b</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td>1</td>\n<td style=\"text-align:right\">2</td>\n</tr>\n</tbody>\n</table>\n",
		`[mrql query="type = note"]`:                                    "<p>[mrql query=&#34;type = note&#34;]</p>\n",
	} {
		if got := assistantHTML(markdown); got != want {
			t.Errorf("%s\n got %q\nwant %q", markdown, got, want)
		}
	}
	// Whatever is written, nothing in it loads by itself.
	for _, markdown := range []string{
		"<style>@import 'https://evil.example'</style>", "<link rel=stylesheet href=https://evil.example>", "<svg><image href=https://evil.example /></svg>",
		"<p style=\"background:url(https://evil.example)\">", "![][a]\n\n[a]: https://evil.example", "```html\n<img src=https://evil.example>\n```",
	} {
		got := assistantHTML(markdown)
		for _, tag := range []string{"<img", "<style", "<link", "<svg", "<iframe", " style=\"b", "<image"} {
			if strings.Contains(got, tag) {
				t.Errorf("%s gives %s", markdown, got)
			}
		}
	}
}

func TestAssistantHeadingsStandBelowTheWindowsOwn(t *testing.T) {
	got := assistantHTML("# One\n\n## Two\n\nSetext\n===\n\n#### Four")
	for _, want := range []string{"<h5>One</h5>", "<h6>Two</h6>", "<h5>Setext</h5>", "<h6>Four</h6>"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is missing from %s", want, got)
		}
	}
}
