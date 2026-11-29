package store

import "testing"

// 搜索来源在写入时从 referrer 解析落列：中文引擎（百度/搜狗/360）的点击
// 仍常带关键字参数，Google/Bing/DDG 出于隐私策略基本只传来源域名——拿得到
// 什么记什么，域名命中即算引擎，关键字尽力而为。
func TestClassifySearch(t *testing.T) {
	for _, x := range []struct {
		ref             string
		engine, keyword string
	}{
		// 百度：wd / word 两个参数名都见过（m 站用 word）。
		{"https://www.baidu.com/s?wd=%E9%80%9A%E8%83%80%E4%BA%A4%E6%98%93&rsv_spt=1", "baidu", "通胀交易"},
		{"https://m.baidu.com/s?word=美联储+加息&from=1000539d", "baidu", "美联储 加息"},
		{"https://baidu.com/s?wd= SPF ", "baidu", "SPF"},
		// 搜狗 / 360 / 神马。
		{"https://www.sogou.com/web?query=%E5%AE%8F%E8%A7%82%E8%B4%A6%E6%9C%AC", "sogou", "宏观账本"},
		{"https://www.so.com/s?q=量化宽松", "so", "量化宽松"},
		{"https://so.m.sm.cn/s?q=周报", "sm", "周报"},
		// 国际引擎：现代浏览器跨站默认只送 origin——无参数也算引擎命中。
		{"https://www.google.com/", "google", ""},
		{"https://www.google.com/search?q=legacy+param&client=firefox", "google", "legacy param"},
		{"https://www.bing.com/", "bing", ""},
		{"https://cn.bing.com/search?q=zzz&form=QBLH", "bing", "zzz"},
		{"https://duckduckgo.com/", "duckduckgo", ""},
		{"https://search.yahoo.com/search?p=abc", "yahoo", "abc"},
		{"https://yandex.com/search/?text=abc", "yandex", "abc"},
		{"https://yandex.ru/search/?text=abc", "yandex", "abc"},
		{"https://www.ecosia.org/search?q=abc", "ecosia", "abc"},
		{"https://search.brave.com/search?q=abc", "brave", "abc"},
		{"https://www.startpage.com/sp/search?query=abc", "startpage", "abc"},
		{"https://kagi.com/search?q=abc", "kagi", "abc"},
		// 非搜索引擎：社交/他站/站内——不参与搜索维度。
		{"https://x.com/home", "", ""},
		{"https://sspai.com/post/88000", "", ""},
		{"https://www.google.com.hk/", "", ""}, // 后缀不匹配 google.com，不强凑
		{"", "", ""},
		{"::::not-a-url", "", ""},
	} {
		engine, keyword := classifySearch(x.ref)
		if engine != x.engine || keyword != x.keyword {
			t.Errorf("classifySearch(%q) = (%q, %q), want (%q, %q)",
				x.ref, engine, keyword, x.engine, x.keyword)
		}
	}
}

// 超长关键字截断到 200 rune，防止异常 referrer 撑爆明细列。
func TestClassifySearchCapsKeyword(t *testing.T) {
	long := make([]rune, 500)
	for i := range long {
		long[i] = '字'
	}
	_, keyword := classifySearch("https://www.baidu.com/s?wd=" + string(long))
	if got := len([]rune(keyword)); got != 200 {
		t.Errorf("keyword len = %d, want 200", got)
	}
}
