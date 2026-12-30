package aws

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

var awsRegionRe = regexp.MustCompile(`^[a-z0-9-]+$`)

type Collector struct {
	Client             *http.Client
	CWEndpoint         string // overridable for tests
	CEEndpoint         string // overridable for tests
	R53DomainsEndpoint string // overridable for tests
}

func New() *Collector {
	return &Collector{
		Client: &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *Collector) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "aws",
		DisplayName: "AWS",
		Category:    "cloud",
		Description: "Monthly spend (free CloudWatch) · Global & China (CNY/USD)",
		DescZh:      "月度账单（默认免费） · 支持国际站与中国区（CNY/USD）",
		Capabilities: collector.ProviderCapabilities{
			HasBalance:            false,
			SupportsDomains:       true,
			DomainAutoRenew:       true,
			DefaultDomainCurrency: "USD",
		},
		Fields: []collector.FieldSchema{
			{Key: "access_key_id", Label: "Access Key ID", LabelZh: "Access Key ID", Type: "password", Required: true, Secret: true, Placeholder: "AKIA...", Section: "auth"},
			{Key: "secret_access_key", Label: "Secret Access Key", LabelZh: "Secret Access Key", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "site", Label: "Site", LabelZh: "站点", Type: "select", Default: "global", Section: "auth", FullWidth: true, Options: []collector.Option{
				{Value: "global", Label: "Global (USD)", LabelZh: "国际站 (USD)"},
				{Value: "cn", Label: "China · Beijing / Ningxia (CNY)", LabelZh: "中国区 (CNY)"},
			}},
			{Key: "sync_domains", Label: "Sync Route 53 Domains (Expiry & Plans)", LabelZh: "自动同步 Route 53 域名（到期与订阅）", Type: "bool", Default: true, Section: "options"},
			{Key: "enable_cost_explorer", Label: "Enable Cost Explorer (Paid API)", LabelZh: "启用 Cost Explorer（按次计费 API）", Type: "bool", Default: false, Help: "Off by default ($0.01/req). Enables per-service & credits.", HelpZh: "默认免费 CloudWatch；开启后 $0.01/次，支持分服务与赠金抵扣", Section: "options"},
			{Key: "promo_credit_total", Label: "Total Promo Credits (Optional)", LabelZh: "AWS 赠金总额度（可选）", Type: "number", Default: 0, Section: "options", DependsOn: "enable_cost_explorer", FullWidth: true},
			{Key: "region", Label: "Region", LabelZh: "区域", Type: "text", Default: "us-east-1", Help: "us-east-1 (Global) / cn-northwest-1 (China)", HelpZh: "国际站默认 us-east-1，中国区默认 cn-northwest-1", Section: "advanced"},
			{Key: "session_token", Label: "Session Token (Optional)", LabelZh: "Session Token（可选）", Type: "password", Secret: true, Section: "advanced"},
		},
	}
}

func (c *Collector) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	ak := strings.TrimSpace(secrets["access_key_id"])
	sk := strings.TrimSpace(secrets["secret_access_key"])
	tok := strings.TrimSpace(secrets["session_token"])
	if ak == "" || sk == "" {
		return nil, fmt.Errorf("aws access_key_id and secret_access_key are required")
	}
	site := strings.ToLower(collector.CfgString(cfg, "site", "global"))
	if site != "cn" {
		site = "global"
	}
	isCN := site == "cn"
	currency := "USD"
	if isCN {
		currency = "CNY"
	}
	region := strings.ToLower(collector.CfgString(cfg, "region", ""))
	if isCN {
		if region == "" || region == "us-east-1" {
			region = "cn-northwest-1"
		}
	} else if region == "" {
		region = "us-east-1"
	}
	if !awsRegionRe.MatchString(region) {
		return nil, fmt.Errorf("invalid aws region %q", region)
	}
	useCE := collector.CfgBool(cfg, "enable_cost_explorer", false)
	now := time.Now().UTC()

	res := &collector.CloudResult{
		Currency: currency,
		Extra:    map[string]any{"source_api": "cloudwatch_free", "site": site},
	}

	var warnings []string
	var domains []collector.DomainItem
	promoTotal := collector.CfgFloat(cfg, "promo_credit_total", 0)

	if useCE {
		ce, creditsApplied, services, err := c.fetchCostExplorer(ctx, ak, sk, tok, region, isCN, now)
		if err != nil {
			return nil, fmt.Errorf("aws cost explorer: %w", err)
		}
		res.MTDSpend = ce
		res.CreditsApplied = creditsApplied
		res.Services = services
		res.Extra["source_api"] = "cost_explorer"
		if promoTotal > 0 {
			res.CreditBalance = math.Max(0, promoTotal-creditsApplied)
			res.Balance = res.CreditBalance
			res.Extra["promo_credit_total"] = promoTotal
		}
	} else {
		est, err := c.fetchCloudWatchEstimatedCharges(ctx, ak, sk, tok, region, isCN, now)
		if err != nil {
			return nil, fmt.Errorf("aws cloudwatch billing: %w", err)
		}
		res.MTDSpend = est
	}

	if !isCN && collector.CfgBool(cfg, "sync_domains", true) {
		doms, err := c.fetchRoute53Domains(ctx, ak, sk, tok, now)
		if err == nil {
			domains = doms
		} else {
			warnings = append(warnings, "route53domains: "+err.Error())
		}
	}

	return &collector.CollectResult{
		Category: "cloud",
		Summary:  fmt.Sprintf("AWS (%s) MTD %.2f %s (%s)", site, res.MTDSpend, res.Currency, res.Extra["source_api"]),
		Cloud:    res,
		Domains:  domains,
		Warnings: warnings,
	}, nil
}

func (c *Collector) fetchCloudWatchEstimatedCharges(ctx context.Context, ak, sk, tok, region string, isCN bool, now time.Time) (float64, error) {
	endpoint := c.CWEndpoint
	if endpoint == "" {
		if isCN {
			endpoint = fmt.Sprintf("https://monitoring.%s.amazonaws.com.cn/", region)
		} else {
			endpoint = fmt.Sprintf("https://monitoring.%s.amazonaws.com/", region)
		}
	}
	curDim := "USD"
	if isCN {
		curDim = "CNY"
	}
	q := url.Values{}
	q.Set("Action", "GetMetricStatistics")
	q.Set("Version", "2010-08-01")
	q.Set("Namespace", "AWS/Billing")
	q.Set("MetricName", "EstimatedCharges")
	q.Set("Dimensions.member.1.Name", "Currency")
	q.Set("Dimensions.member.1.Value", curDim)
	q.Set("StartTime", now.Add(-24*time.Hour).Format(time.RFC3339))
	q.Set("EndTime", now.Format(time.RFC3339))
	q.Set("Period", "21600")
	q.Set("Statistics.member.1", "Maximum")

	body := []byte(q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	SignV4(req, body, ak, sk, tok, region, "monitoring", now)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), ak, sk, tok))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), ak, sk, tok), 300))
	}
	var parsed struct {
		Datapoints []struct {
			Maximum   float64 `xml:"Maximum"`
			Timestamp string  `xml:"Timestamp"`
		} `xml:"GetMetricStatisticsResult>Datapoints>member"`
	}
	if err := xml.Unmarshal(raw, &parsed); err != nil {
		return 0, fmt.Errorf("parse cloudwatch xml: %w", err)
	}
	var latest float64
	var latestTime time.Time
	hasDatapoint := false
	for _, dp := range parsed.Datapoints {
		t, _ := time.Parse(time.RFC3339, dp.Timestamp)
		if !hasDatapoint || t.After(latestTime) || (t.Equal(latestTime) && dp.Maximum > latest) {
			latest = dp.Maximum
			latestTime = t
			hasDatapoint = true
		}
	}
	return latest, nil
}

func (c *Collector) fetchCostExplorer(ctx context.Context, ak, sk, tok, region string, isCN bool, now time.Time) (float64, float64, []db.CloudServiceCost, error) {
	signRegion := "us-east-1"
	defaultUnit := "USD"
	if isCN {
		signRegion = "cn-northwest-1"
		defaultUnit = "CNY"
	}
	endpoint := c.CEEndpoint
	if endpoint == "" {
		if isCN {
			endpoint = "https://ce.cn-northwest-1.amazonaws.com.cn/"
		} else {
			endpoint = "https://ce.us-east-1.amazonaws.com/"
		}
	}
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	end := now.Format("2006-01-02")
	if end == start {
		end = now.AddDate(0, 0, 1).Format("2006-01-02")
	}
	var netTotal, creditsApplied float64
	bySvc := map[string]float64{}
	svcUnit := map[string]string{}
	nextPageToken := ""
	for page := 0; page < 10; page++ {
		payload := map[string]any{
			"TimePeriod":  map[string]string{"Start": start, "End": end},
			"Granularity": "MONTHLY",
			"Metrics":     []string{"UnblendedCost"},
			"GroupBy": []map[string]string{
				{"Type": "DIMENSION", "Key": "SERVICE"},
				{"Type": "DIMENSION", "Key": "RECORD_TYPE"},
			},
		}
		if nextPageToken != "" {
			payload["NextPageToken"] = nextPageToken
		}
		body, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return 0, 0, nil, err
		}
		req.Header.Set("Content-Type", "application/x-amz-json-1.1")
		req.Header.Set("X-Amz-Target", "AWSInsightsIndexService.GetCostAndUsage")
		SignV4(req, body, ak, sk, tok, signRegion, "ce", now)

		resp, err := c.httpClient().Do(req)
		if err != nil {
			return 0, 0, nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), ak, sk, tok))
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 {
			return 0, 0, nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), ak, sk, tok), 300))
		}
		var ceResp struct {
			NextPageToken string `json:"NextPageToken"`
			ResultsByTime []struct {
				Groups []struct {
					Keys    []string `json:"Keys"`
					Metrics map[string]struct {
						Amount string `json:"Amount"`
						Unit   string `json:"Unit"`
					} `json:"Metrics"`
				} `json:"Groups"`
			} `json:"ResultsByTime"`
		}
		if err := json.Unmarshal(raw, &ceResp); err != nil {
			return 0, 0, nil, err
		}
		for _, r := range ceResp.ResultsByTime {
			for _, g := range r.Groups {
				m := g.Metrics["UnblendedCost"]
				amt, _ := strconv.ParseFloat(m.Amount, 64)
				if amt == 0 {
					continue
				}
				svc := "Unknown"
				if len(g.Keys) > 0 {
					svc = g.Keys[0]
				}
				recordType := ""
				if len(g.Keys) > 1 {
					recordType = g.Keys[1]
				}
				unit := m.Unit
				if unit == "" {
					unit = defaultUnit
				}
				netTotal += amt
				if strings.EqualFold(recordType, "Credit") {
					creditsApplied += math.Abs(amt)
					continue
				}
				if amt > 0 {
					bySvc[svc] += amt
					svcUnit[svc] = unit
				}
			}
		}
		nt := strings.TrimSpace(ceResp.NextPageToken)
		if nt == "" || nt == nextPageToken {
			break
		}
		nextPageToken = nt
	}
	var services []db.CloudServiceCost
	for svc, amt := range bySvc {
		services = append(services, db.CloudServiceCost{Service: svc, Amount: amt, Currency: svcUnit[svc]})
	}
	sort.Slice(services, func(i, j int) bool { return services[i].Amount > services[j].Amount })
	return math.Max(0, netTotal), creditsApplied, services, nil
}

func (c *Collector) fetchRoute53Domains(ctx context.Context, ak, sk, tok string, now time.Time) ([]collector.DomainItem, error) {
	endpoint := c.R53DomainsEndpoint
	if endpoint == "" {
		endpoint = "https://route53domains.us-east-1.amazonaws.com/"
	}
	var out []collector.DomainItem
	marker := ""
	for page := 0; page < 10; page++ {
		payload := map[string]any{"MaxItems": 100}
		if marker != "" {
			payload["Marker"] = marker
		}
		body, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-amz-json-1.1")
		req.Header.Set("X-Amz-Target", "Route53Domains_v20140515.ListDomains")
		SignV4(req, body, ak, sk, tok, "us-east-1", "route53domains", now)

		resp, err := c.httpClient().Do(req)
		if err != nil {
			return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), ak, sk, tok))
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), ak, sk, tok), 300))
		}
		var parsed struct {
			NextPageMarker string `json:"NextPageMarker"`
			Domains        []struct {
				DomainName string  `json:"DomainName"`
				AutoRenew  bool    `json:"AutoRenew"`
				Expiry     float64 `json:"Expiry"`
			} `json:"Domains"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, err
		}
		for _, d := range parsed.Domains {
			if d.DomainName == "" {
				continue
			}
			exp := ""
			if d.Expiry > 0 {
				exp = time.Unix(int64(d.Expiry), 0).UTC().Format(time.RFC3339)
			}
			out = append(out, collector.DomainItem{
				Domain:    strings.ToLower(d.DomainName),
				Registrar: "aws",
				ExpiresAt: exp,
				AutoRenew: d.AutoRenew,
			})
		}
		next := strings.TrimSpace(parsed.NextPageMarker)
		if next == "" || next == marker || len(parsed.Domains) == 0 {
			break
		}
		marker = next
	}
	return out, nil
}

func (c *Collector) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// SignV4 signs an HTTP request using AWS Signature Version 4 (AWS4-HMAC-SHA256).
func SignV4(req *http.Request, payload []byte, accessKey, secretKey, sessionToken, region, service string, now time.Time) string {
	amzDate := now.UTC().Format("20060102T150405Z")
	dateStamp := now.UTC().Format("20060102")
	payloadHash := sha256Hex(payload)

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("Host", req.URL.Host)
	if sessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", sessionToken)
	}

	canonicalHeadersMap := map[string]string{
		"host":       strings.TrimSpace(req.URL.Host),
		"x-amz-date": amzDate,
	}
	for _, h := range []string{"Content-Type", "X-Amz-Target", "X-Amz-Security-Token"} {
		if v := strings.TrimSpace(req.Header.Get(h)); v != "" {
			canonicalHeadersMap[strings.ToLower(h)] = v
		}
	}
	headerKeys := make([]string, 0, len(canonicalHeadersMap))
	for k := range canonicalHeadersMap {
		headerKeys = append(headerKeys, k)
	}
	sort.Strings(headerKeys)

	var canonHeaders strings.Builder
	for _, k := range headerKeys {
		canonHeaders.WriteString(k)
		canonHeaders.WriteByte(':')
		canonHeaders.WriteString(canonicalHeadersMap[k])
		canonHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(headerKeys, ";")

	uri := req.URL.EscapedPath()
	if uri == "" {
		uri = "/"
	}
	canonicalReq := strings.Join([]string{
		req.Method,
		uri,
		canonicalQuery(req.URL.Query()),
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, service)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonicalReq)),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, scope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)
	return signature
}

func canonicalQuery(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, awsURIEncode(k)+"="+awsURIEncode(v))
		}
	}
	return strings.Join(parts, "&")
}

func awsURIEncode(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}
