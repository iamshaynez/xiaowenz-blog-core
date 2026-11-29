package admin

// countryNames 把 CF-IPCountry 的 ISO-3166-1 alpha-2 码翻成中文展示名。
// 只收常见来源国家的译名，其余原样显示码值；特殊码 T1 = Tor 出口。
var countryNames = map[string]string{
	"CN": "中国", "HK": "香港", "TW": "台湾", "JP": "日本", "KR": "韩国",
	"SG": "新加坡", "MY": "马来西亚", "TH": "泰国", "VN": "越南", "ID": "印度尼西亚",
	"PH": "菲律宾", "IN": "印度", "AE": "阿联酋", "SA": "沙特阿拉伯", "TR": "土耳其",
	"US": "美国", "CA": "加拿大", "MX": "墨西哥", "BR": "巴西", "AR": "阿根廷",
	"GB": "英国", "IE": "爱尔兰", "FR": "法国", "DE": "德国", "NL": "荷兰",
	"BE": "比利时", "AT": "奥地利", "CH": "瑞士", "IT": "意大利", "ES": "西班牙",
	"PT": "葡萄牙", "PL": "波兰", "SE": "瑞典", "NO": "挪威", "DK": "丹麦",
	"FI": "芬兰", "UA": "乌克兰", "RU": "俄罗斯", "AU": "澳大利亚", "NZ": "新西兰",
	"T1": "Tor 网络",
}

// countryName renders a stats country bucket: "" is 未知 (no Cloudflare header
// on that request), known codes get their Chinese name, others show the code.
func countryName(code string) string {
	if code == "" {
		return "未知"
	}
	if name, ok := countryNames[code]; ok {
		return name
	}
	return code
}
