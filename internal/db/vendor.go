package db

import "strings"

var exactVendorAliases = map[string]string{
	// Cloud & VPS panels
	"aliyun":               "aliyun",
	"alibaba":              "aliyun",
	"alibaba cloud":        "aliyun",
	"alibaba cloud inc":    "aliyun",
	"alibaba cloud inc.":   "aliyun",
	"hichina":              "aliyun",
	"万网":                   "aliyun",
	"阿里云":                  "aliyun",
	"tencent":              "tencent",
	"tencent cloud":        "tencent",
	"dnspod":               "tencent",
	"腾讯云":                  "tencent",
	"huawei":               "huawei",
	"huawei cloud":         "huawei",
	"华为云":                  "huawei",
	"ctyun":                "ctyun",
	"china telecom cloud":  "ctyun",
	"天翼云":                  "ctyun",
	"aws":                  "aws",
	"aws china":            "aws",
	"aws cn":               "aws",
	"awscn":                "aws",
	"aws 中国":               "aws",
	"amazon":               "aws",
	"amazon web services":  "aws",
	"amazon registrar":     "aws",
	"aws route 53":         "aws",
	"route 53":             "aws",
	"route53":              "aws",
	"gcp":                  "gcp",
	"google cloud":         "gcp",
	"google cloud platform": "gcp",
	"azure":                "azure",
	"azure china":          "azure",
	"azure 世纪互联":           "azure",
	"世纪互联":                 "azure",
	"21vianet":             "azure",
	"microsoft azure":      "azure",
	"cloudflare":           "cloudflare",
	"cloudflare registrar": "cloudflare",
	"digitalocean":         "digitalocean",
	"digital ocean":        "digitalocean",
	"vultr":                "vultr",
	"linode":               "linode",
	"akamai / linode":      "linode",
	"linode / akamai":      "linode",
	"hetzner":              "hetzner",
	"hetzner cloud":        "hetzner",
	"hetzner online":       "hetzner",
	"virtfusion":           "virtfusion",
	"virtualizor":          "virtualizor",
	// Registrars
	"spaceship": "spaceship",
	"dynadot":   "dynadot",
	"sav":       "sav",
	"sav.com":   "sav",
	"rdap":      "rdap",
	// AI platforms
	"openai":          "openai",
	"openrouter":      "openrouter",
	"deepseek":        "deepseek",
	"siliconflow":     "siliconflow",
	"硅基流动":            "siliconflow",
	"moonshot":        "moonshot",
	"moonshot / kimi": "moonshot",
	"kimi":            "moonshot",
	"custom_ai":       "custom_ai",
	// Internal synthetic vendor
	"homelab power": "homelab_power",
	"homelab_power": "homelab_power",
	"机房电费":          "homelab_power",
}

// NormalizeVendor maps known provider, registrar, RDAP vCard, and localized display aliases
// to canonical lowercase provider slugs while preserving unknown custom vendor names verbatim (trimmed).
func NormalizeVendor(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if slug, ok := exactVendorAliases[lower]; ok {
		return slug
	}

	// Strip common corporate / registrar suffixes for RDAP & LLM alias matching.
	cleaned := strings.TrimRight(lower, ".")
	for _, suffix := range []string{
		", inc", " inc", ", llc", " llc", ", ltd", " ltd",
		" limited", " co., ltd", " pte. ltd", " gmbh",
		" computing", " (china)", " registrar",
	} {
		cleaned = strings.TrimSpace(strings.TrimSuffix(cleaned, suffix))
	}
	if slug, ok := exactVendorAliases[cleaned]; ok {
		return slug
	}

	// Conservative prefix checks (never match arbitrary substrings like "saving" -> "sav").
	switch {
	case strings.HasPrefix(lower, "alibaba cloud"), strings.HasPrefix(lower, "hichina"), strings.HasPrefix(lower, "阿里云"):
		return "aliyun"
	case strings.HasPrefix(lower, "tencent cloud"), strings.HasPrefix(lower, "dnspod"), strings.HasPrefix(lower, "腾讯云"):
		return "tencent"
	case strings.HasPrefix(lower, "huawei cloud"), strings.HasPrefix(lower, "华为云"):
		return "huawei"
	case strings.HasPrefix(lower, "ctyun"), strings.HasPrefix(lower, "天翼云"):
		return "ctyun"
	case strings.HasPrefix(lower, "amazon registrar"), strings.HasPrefix(lower, "amazon web services"), strings.HasPrefix(lower, "aws route 53"):
		return "aws"
	case strings.HasPrefix(lower, "google cloud"):
		return "gcp"
	case strings.HasPrefix(lower, "microsoft azure"):
		return "azure"
	case strings.HasPrefix(lower, "cloudflare,") || strings.HasPrefix(lower, "cloudflare "):
		return "cloudflare"
	case strings.HasPrefix(lower, "spaceship,") || strings.HasPrefix(lower, "spaceship "):
		return "spaceship"
	case strings.HasPrefix(lower, "dynadot,") || strings.HasPrefix(lower, "dynadot "):
		return "dynadot"
	case strings.HasPrefix(lower, "sav.com"):
		return "sav"
	case strings.HasPrefix(lower, "siliconflow"), strings.HasPrefix(lower, "硅基流动"):
		return "siliconflow"
	case strings.HasPrefix(lower, "moonshot"):
		return "moonshot"
	}
	return trimmed
}

// IsSameVendor reports whether two vendor strings refer to the same canonical vendor (case-insensitive).
func IsSameVendor(a, b string) bool {
	na := NormalizeVendor(a)
	nb := NormalizeVendor(b)
	return na != "" && strings.EqualFold(na, nb)
}
