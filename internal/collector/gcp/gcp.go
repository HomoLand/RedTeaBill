package gcp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/notify"
)

var (
	safeTableRe = regexp.MustCompile(`^[a-zA-Z0-9_.\-]+$`)
	safeDateRe  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

type ServiceAccount struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	ProjectID   string `json:"project_id"`
	TokenURI    string `json:"token_uri"`
}

type Collector struct {
	Client          *http.Client
	TokenURIOverride string
	BQBaseURL       string
}

func New() *Collector {
	return &Collector{Client: &http.Client{Timeout: 25 * time.Second}}
}

func (c *Collector) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "gcp",
		DisplayName: "Google Cloud",
		Category:    "cloud",
		Description: "BigQuery monthly spend & credits · Optional credit balance",
		DescZh:      "BigQuery 月度账单与赠金 · 可选剩余赠金估算",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: false,
		},
		Fields: []collector.FieldSchema{
			{Key: "service_account_json", Label: "Service Account JSON", LabelZh: "Service Account JSON", Type: "textarea", Required: true, Secret: true, Placeholder: `{"type":"service_account",...}`, Section: "auth", FullWidth: true},
			{Key: "billing_table", Label: "BigQuery Billing Export Table", LabelZh: "BigQuery 账单导出表", Type: "text", Required: true, Placeholder: "my-proj.billing_export.gcp_billing_export_v1_XXXXXX", Section: "auth", FullWidth: true},
			{Key: "promo_credit_total", Label: "Total Promo Credit (Optional)", LabelZh: "赠金总额度（可选，如 $300）", Type: "number", Default: 0, Section: "options"},
			{Key: "promo_credit_start_date", Label: "Promo Credit Start Date (YYYY-MM-DD)", LabelZh: "赠金起始日期（YYYY-MM-DD）", Type: "text", Placeholder: "2026-01-01", Section: "options", DependsOn: "promo_credit_total"},
			{Key: "project_id", Label: "Query Project ID (Optional)", LabelZh: "查询项目 ID（可选）", Type: "text", Help: "Defaults to project_id inside Service Account JSON.", HelpZh: "默认使用 SA JSON 中的 project_id。", Section: "advanced"},
			{Key: "currency", Label: "Billing Currency", LabelZh: "账单币种", Type: "text", Default: "USD", Section: "advanced"},
		},
	}
}

func (c *Collector) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	saRaw := strings.TrimSpace(secrets["service_account_json"])
	if saRaw == "" {
		return nil, fmt.Errorf("gcp service_account_json is required")
	}
	var sa ServiceAccount
	if err := json.Unmarshal([]byte(saRaw), &sa); err != nil {
		return nil, fmt.Errorf("invalid service account JSON: %w", err)
	}
	if sa.ClientEmail == "" || sa.PrivateKey == "" {
		return nil, fmt.Errorf("service account JSON missing client_email or private_key")
	}

	table := collector.CfgString(cfg, "billing_table", "")
	if table == "" || !safeTableRe.MatchString(table) {
		return nil, fmt.Errorf("invalid BigQuery billing_table name")
	}
	projectID := collector.CfgString(cfg, "project_id", sa.ProjectID)
	if projectID == "" {
		return nil, fmt.Errorf("gcp project_id is required")
	}
	currency := strings.ToUpper(collector.CfgString(cfg, "currency", "USD"))

	tokenURI := c.TokenURIOverride
	if tokenURI == "" {
		tokenURI = sa.TokenURI
	}
	if tokenURI == "" {
		tokenURI = "https://oauth2.googleapis.com/token"
	}
	if err := notify.ValidateHTTPURL(tokenURI); err != nil {
		return nil, fmt.Errorf("invalid gcp token_uri: %w", err)
	}

	now := time.Now().UTC()
	assertion, err := BuildRS256JWT(sa.ClientEmail, sa.PrivateKey, "https://www.googleapis.com/auth/bigquery.readonly", tokenURI, now)
	if err != nil {
		return nil, fmt.Errorf("sign RS256 JWT: %w", err)
	}

	accessToken, err := c.exchangeToken(ctx, tokenURI, assertion)
	if err != nil {
		return nil, fmt.Errorf("exchange oauth token: %w", err)
	}

	mtd, creditsApplied, services, err := c.queryBigQuery(ctx, accessToken, projectID, table, currency, now)
	if err != nil {
		return nil, fmt.Errorf("query bigquery billing: %w", err)
	}

	cloudRes := &collector.CloudResult{
		MTDSpend:       mtd,
		CreditsApplied: creditsApplied,
		Currency:       currency,
		Services:       services,
		Extra:          map[string]any{"billing_table": table, "project_id": projectID},
	}
	var warnings []string
	promoTotal := collector.CfgFloat(cfg, "promo_credit_total", 0)
	if promoTotal > 0 {
		startDate := collector.CfgString(cfg, "promo_credit_start_date", "")
		if startDate != "" && !safeDateRe.MatchString(startDate) {
			return nil, fmt.Errorf("invalid promo_credit_start_date (expected YYYY-MM-DD)")
		}
		used, err := c.queryCumulativeCreditsUsed(ctx, accessToken, projectID, table, startDate)
		if err == nil {
			cloudRes.CreditBalance = math.Max(0, promoTotal-used)
			cloudRes.Balance = cloudRes.CreditBalance
			cloudRes.Extra["promo_credit_total"] = promoTotal
			cloudRes.Extra["promo_credit_used"] = used
		} else {
			warnings = append(warnings, "promo_credits: "+err.Error())
		}
	}

	return &collector.CollectResult{
		Category: "cloud",
		Summary:  fmt.Sprintf("GCP MTD %.2f %s (%d services)", mtd, currency, len(services)),
		Cloud:    cloudRes,
		Warnings: warnings,
	}, nil
}

// BuildRS256JWT creates an RS256-signed OAuth2 JWT assertion using Go stdlib.
func BuildRS256JWT(clientEmail, pemKey, scope, audience string, now time.Time) (string, error) {
	privKey, err := parseRSAPrivateKey(pemKey)
	if err != nil {
		return "", err
	}
	header := `{"alg":"RS256","typ":"JWT"}`
	claims := map[string]any{
		"iss":   clientEmail,
		"scope": scope,
		"aud":   audience,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	}
	claimsBytes, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString([]byte(header)) + "." + base64.RawURLEncoding.EncodeToString(claimsBytes)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, privKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func parseRSAPrivateKey(pemStr string) (*rsa.PrivateKey, error) {
	normalized := strings.ReplaceAll(pemStr, `\n`, "\n")
	block, _ := pem.Decode([]byte(normalized))
	if block == nil {
		return nil, fmt.Errorf("failed to decode PEM private key")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rk, ok := key.(*rsa.PrivateKey); ok {
			return rk, nil
		}
		return nil, fmt.Errorf("PKCS8 key is not RSA")
	}
	return x509.ParsePKCS1PrivateKey(block.Bytes)
}

func (c *Collector) exchangeToken(ctx context.Context, tokenURI, assertion string) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
	form.Set("assertion", assertion)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("%s", collector.RedactSecrets(err.Error(), assertion))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), assertion), 300))
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("empty access_token in response")
	}
	return out.AccessToken, nil
}

func (c *Collector) queryBigQuery(ctx context.Context, token, projectID, table, currency string, now time.Time) (float64, float64, []db.CloudServiceCost, error) {
	base := c.BQBaseURL
	if base == "" {
		base = "https://bigquery.googleapis.com"
	}
	invoiceMonth := now.Format("200601")
	sql := fmt.Sprintf("SELECT service.description AS service, SUM(cost) AS gross_cost, ABS(SUM(IFNULL((SELECT SUM(c.amount) FROM UNNEST(credits) c), 0))) AS credits_applied, SUM(cost) + SUM(IFNULL((SELECT SUM(c.amount) FROM UNNEST(credits) c), 0)) AS net_cost FROM `%s` WHERE invoice.month = '%s' GROUP BY service ORDER BY net_cost DESC", table, invoiceMonth)

	body, _ := json.Marshal(map[string]any{
		"query":        sql,
		"useLegacySql": false,
		"timeoutMs":    20000,
	})
	endpoint := fmt.Sprintf("%s/bigquery/v2/projects/%s/queries", strings.TrimRight(base, "/"), url.PathEscape(projectID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), token))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return 0, 0, nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), token), 300))
	}
	var bq struct {
		Rows []struct {
			F []struct {
				V any `json:"v"`
			} `json:"f"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(raw, &bq); err != nil {
		return 0, 0, nil, err
	}
	var netTotal, creditsApplied float64
	var services []db.CloudServiceCost
	for _, row := range bq.Rows {
		if len(row.F) < 2 {
			continue
		}
		svc := "Unknown"
		if row.F[0].V != nil {
			svc = fmt.Sprint(row.F[0].V)
		}
		if len(row.F) >= 4 {
			applied, _ := strconv.ParseFloat(fmt.Sprint(row.F[2].V), 64)
			netAmt, _ := strconv.ParseFloat(fmt.Sprint(row.F[3].V), 64)
			creditsApplied += applied
			netTotal += netAmt
			if netAmt > 0 {
				services = append(services, db.CloudServiceCost{Service: svc, Amount: netAmt, Currency: currency})
			}
		} else {
			amt, _ := strconv.ParseFloat(fmt.Sprint(row.F[1].V), 64)
			netTotal += amt
			if amt > 0 {
				services = append(services, db.CloudServiceCost{Service: svc, Amount: amt, Currency: currency})
			}
		}
	}
	return math.Max(0, netTotal), creditsApplied, services, nil
}

func (c *Collector) queryCumulativeCreditsUsed(ctx context.Context, token, projectID, table, startDate string) (float64, error) {
	base := c.BQBaseURL
	if base == "" {
		base = "https://bigquery.googleapis.com"
	}
	sql := fmt.Sprintf("SELECT ABS(SUM(IFNULL((SELECT SUM(c.amount) FROM UNNEST(credits) c), 0))) AS used_credits FROM `%s`", table)
	if startDate != "" {
		sql += fmt.Sprintf(" WHERE usage_start_time >= TIMESTAMP('%s')", startDate)
	}
	body, _ := json.Marshal(map[string]any{
		"query":        sql,
		"useLegacySql": false,
		"timeoutMs":    20000,
	})
	endpoint := fmt.Sprintf("%s/bigquery/v2/projects/%s/queries", strings.TrimRight(base, "/"), url.PathEscape(projectID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), token))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), token), 300))
	}
	var bq struct {
		Rows []struct {
			F []struct {
				V any `json:"v"`
			} `json:"f"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(raw, &bq); err != nil {
		return 0, err
	}
	if len(bq.Rows) == 0 || len(bq.Rows[0].F) == 0 || bq.Rows[0].F[0].V == nil {
		return 0, nil
	}
	used, _ := strconv.ParseFloat(fmt.Sprint(bq.Rows[0].F[0].V), 64)
	return used, nil
}

func (c *Collector) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 25 * time.Second}
}
