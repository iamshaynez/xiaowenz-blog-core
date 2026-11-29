package store

import (
	"net/url"
	"strings"
)

// maxKeywordLen bounds the keyword column: a pathological referrer must not
// inflate the hot layer (200 runes ≈ 600 bytes UTF-8, plenty for a query).
const maxKeywordLen = 200

// searchEngines maps the engine id (stored in pageviews.engine) to the domains
// whose host matches it (host == domain or host ends "."+domain) and the
// referrer query params that carry the search terms, engine-specific first.
// Google/Bing/DDG stopped sending terms years ago, but the domain hit still
// identifies the engine; Baidu/Sogou/360 clicks usually still carry them.
var searchEngines = map[string]struct {
	domains  []string
	params   []string
	fallback []string
}{
	"google":     {[]string{"google.com"}, []string{"q"}, genericKeywordParams},
	"bing":       {[]string{"bing.com"}, []string{"q"}, genericKeywordParams},
	"baidu":      {[]string{"baidu.com"}, []string{"wd", "word"}, genericKeywordParams},
	"sogou":      {[]string{"sogou.com"}, []string{"query"}, genericKeywordParams},
	"so":         {[]string{"so.com", "haosou.com"}, []string{"q"}, genericKeywordParams},
	"sm":         {[]string{"sm.cn"}, []string{"q"}, genericKeywordParams},
	"duckduckgo": {[]string{"duckduckgo.com"}, []string{"q"}, genericKeywordParams},
	"yahoo":      {[]string{"yahoo.com"}, []string{"p"}, genericKeywordParams},
	"yandex":     {[]string{"yandex.com", "yandex.ru"}, []string{"text"}, genericKeywordParams},
	"ecosia":     {[]string{"ecosia.org"}, []string{"q"}, genericKeywordParams},
	"brave":      {[]string{"brave.com"}, []string{"q"}, genericKeywordParams},
	"startpage":  {[]string{"startpage.com"}, []string{"query"}, genericKeywordParams},
	"kagi":       {[]string{"kagi.com"}, []string{"q"}, genericKeywordParams},
}

// genericKeywordParams is the last-resort param scan so an unknown layout of a
// known engine still yields its terms when present.
var genericKeywordParams = []string{"q", "wd", "word", "query", "kw", "p", "text"}

// classifySearch derives (engine, keyword) from a raw referrer string.
// Non-engine referrers — social links, other blogs, the empty string — yield
// ("", "") and stay out of the search dimension entirely (they remain visible
// in the referrer table). Keyword is URL-decoded, whitespace-trimmed and
// capped; an engine with no usable terms yields (engine, "").
func classifySearch(referrer string) (engine, keyword string) {
	u, err := url.Parse(strings.TrimSpace(referrer))
	if err != nil {
		return "", ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", ""
	}
	for id, e := range searchEngines {
		if !matchesDomain(host, e.domains) {
			continue
		}
		q := u.Query()
		for _, param := range append(e.params, e.fallback...) {
			if v := strings.TrimSpace(q.Get(param)); v != "" {
				return id, capKeyword(v)
			}
		}
		return id, ""
	}
	return "", ""
}

func matchesDomain(host string, domains []string) bool {
	for _, d := range domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func capKeyword(kw string) string {
	kw = strings.TrimSpace(kw)
	runes := []rune(kw)
	if len(runes) > maxKeywordLen {
		return string(runes[:maxKeywordLen])
	}
	return kw
}
