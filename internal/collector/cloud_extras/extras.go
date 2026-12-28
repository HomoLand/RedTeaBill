package cloud_extras

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

// --- DigitalOcean ---

type DigitalOcean struct {
	Client  *http.Client
	BaseURL string
}

func NewDigitalOcean() *DigitalOcean {
	return &DigitalOcean{Client: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://api.digitalocean.com"}
}

func (d *DigitalOcean) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider: "digitalocean", DisplayName: "DigitalOcean", Category: "cloud",
		Description: "Balance & MTD spend · Optional Droplet sync",
		DescZh:      "账户余额与当月消耗 · 可选同步 Droplet 实例",
		Capabilities: collector.ProviderCapabilities{
			HasBalance:          true,
			MTDDedupsSyncedSubs: true,
		},
		Fields: []collector.FieldSchema{
			{Key: "api_token", Label: "Personal Access Token", LabelZh: "API Token", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
			{Key: "sync_instances", Label: "Sync Droplets", LabelZh: "自动同步云主机", Type: "bool", Default: false, Section: "options"},
		},
	}
}

func (d *DigitalOcean) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	tok := strings.TrimSpace(secrets["api_token"])
	if tok == "" {
		return nil, fmt.Errorf("digitalocean api_token is required")
	}
	base := strings.TrimRight(d.BaseURL, "/")
	raw, err := bearerGet(ctx, d.Client, base+"/v2/customers/my/balance", tok)
	if err != nil {
		return nil, err
	}
	var resp struct {
		MonthToDateUsage   string `json:"month_to_date_usage"`
		AccountBalance     string `json:"account_balance"`
		MonthToDateBalance string `json:"month_to_date_balance"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	mtd, _ := strconv.ParseFloat(resp.MonthToDateUsage, 64)
	bal, _ := strconv.ParseFloat(resp.AccountBalance, 64)
	// DigitalOcean returns negative account_balance for credit and positive for amount owed.
	bal = -bal
	if bal == 0 {
		bal = 0
	}
	var syncedSubs []collector.SyncedSubscription
	var warnings []string
	if collector.CfgBool(cfg, "sync_instances", false) {
		if dRaw, err := bearerGet(ctx, d.Client, base+"/v2/droplets?per_page=100", tok); err == nil {
			var dr struct {
				Droplets []struct {
					ID        int64  `json:"id"`
					Name      string `json:"name"`
					CreatedAt string `json:"created_at"`
					Size      struct {
						PriceMonthly float64 `json:"price_monthly"`
					} `json:"size"`
				} `json:"droplets"`
			}
			if json.Unmarshal(dRaw, &dr) == nil {
				now := time.Now().UTC()
				for _, drp := range dr.Droplets {
					syncedSubs = append(syncedSubs, collector.SyncedSubscription{
						ExternalKey:     fmt.Sprintf("droplet:%d", drp.ID),
						Name:            drp.Name,
						Category:        "vps",
						Vendor:          "digitalocean",
						Currency:        "USD",
						Amount:          drp.Size.PriceMonthly,
						BillingCycle:    "monthly",
						NextRenewalDate: nextMonthlyFromCreated(drp.CreatedAt, now),
						AutoRenew:       true,
						LinkedEntity:    drp.Name,
					})
				}
			}
		} else {
			warnings = append(warnings, "droplets: "+err.Error())
		}
	}
	return &collector.CollectResult{
		Category:      "cloud",
		Summary:       fmt.Sprintf("DigitalOcean balance %.2f USD, MTD %.2f USD", bal, mtd),
		Cloud:         &collector.CloudResult{Balance: bal, MTDSpend: mtd, Currency: "USD"},
		Subscriptions: syncedSubs,
		Warnings:      warnings,
	}, nil
}

// --- Vultr ---

type Vultr struct {
	Client  *http.Client
	BaseURL string
}

func NewVultr() *Vultr {
	return &Vultr{Client: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://api.vultr.com"}
}

func (v *Vultr) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider: "vultr", DisplayName: "Vultr", Category: "cloud",
		Description: "Balance & pending spend · Optional instance sync",
		DescZh:      "账户余额与待出账消耗 · 可选同步云主机实例",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: true,
		},
		Fields: []collector.FieldSchema{
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
			{Key: "sync_instances", Label: "Sync Instances", LabelZh: "自动同步云主机", Type: "bool", Default: false, Section: "options"},
		},
	}
}

func (v *Vultr) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	tok := strings.TrimSpace(secrets["api_key"])
	if tok == "" {
		return nil, fmt.Errorf("vultr api_key is required")
	}
	base := strings.TrimRight(v.BaseURL, "/")
	raw, err := bearerGet(ctx, v.Client, base+"/v2/account", tok)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Account struct {
			Balance        float64 `json:"balance"`
			PendingCharges float64 `json:"pending_charges"`
		} `json:"account"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	// Vultr returns negative balance for credit and positive for amount owed.
	bal := -resp.Account.Balance
	if bal == 0 {
		bal = 0
	}
	var syncedSubs []collector.SyncedSubscription
	var warnings []string
	if collector.CfgBool(cfg, "sync_instances", false) {
		if iRaw, err := bearerGet(ctx, v.Client, base+"/v2/instances?per_page=100", tok); err == nil {
			var ir struct {
				Instances []struct {
					ID          string `json:"id"`
					Label       string `json:"label"`
					DateCreated string `json:"date_created"`
				} `json:"instances"`
			}
			if json.Unmarshal(iRaw, &ir) == nil {
				now := time.Now().UTC()
				for _, inst := range ir.Instances {
					name := inst.Label
					if name == "" {
						name = inst.ID
					}
					syncedSubs = append(syncedSubs, collector.SyncedSubscription{
						ExternalKey:     "inst:" + inst.ID,
						Name:            name,
						Category:        "vps",
						Vendor:          "vultr",
						Currency:        "USD",
						BillingCycle:    "monthly",
						NextRenewalDate: nextMonthlyFromCreated(inst.DateCreated, now),
						AutoRenew:       true,
						LinkedEntity:    name,
					})
				}
			}
		} else {
			warnings = append(warnings, "instances: "+err.Error())
		}
	}
	return &collector.CollectResult{
		Category:      "cloud",
		Summary:       fmt.Sprintf("Vultr balance %.2f USD, MTD %.2f USD", bal, resp.Account.PendingCharges),
		Cloud:         &collector.CloudResult{Balance: bal, MTDSpend: resp.Account.PendingCharges, Currency: "USD"},
		Subscriptions: syncedSubs,
		Warnings:      warnings,
	}, nil
}

// --- Linode (Akamai) ---

type Linode struct {
	Client  *http.Client
	BaseURL string
}

func NewLinode() *Linode {
	return &Linode{Client: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://api.linode.com"}
}

func (l *Linode) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider: "linode", DisplayName: "Linode / Akamai", Category: "cloud",
		Description: "Balance & uninvoiced spend · Optional instance sync",
		DescZh:      "账户余额与未出账消耗 · 可选同步云主机实例",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: true,
		},
		Fields: []collector.FieldSchema{
			{Key: "api_token", Label: "API Token", LabelZh: "API Token", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
			{Key: "sync_instances", Label: "Sync Linodes", LabelZh: "自动同步云主机", Type: "bool", Default: false, Section: "options"},
		},
	}
}

func (l *Linode) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	tok := strings.TrimSpace(secrets["api_token"])
	if tok == "" {
		return nil, fmt.Errorf("linode api_token is required")
	}
	base := strings.TrimRight(l.BaseURL, "/")
	raw, err := bearerGet(ctx, l.Client, base+"/v4/account", tok)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Balance           float64 `json:"balance"`
		BalanceUninvoiced float64 `json:"balance_uninvoiced"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	// Linode returns negative balance for credit and positive for amount owed.
	bal := -resp.Balance
	if bal == 0 {
		bal = 0
	}
	var syncedSubs []collector.SyncedSubscription
	var warnings []string
	if collector.CfgBool(cfg, "sync_instances", false) {
		if iRaw, err := bearerGet(ctx, l.Client, base+"/v4/linode/instances?page_size=100", tok); err == nil {
			var ir struct {
				Data []struct {
					ID      int64  `json:"id"`
					Label   string `json:"label"`
					Created string `json:"created"`
				} `json:"data"`
			}
			if json.Unmarshal(iRaw, &ir) == nil {
				now := time.Now().UTC()
				for _, inst := range ir.Data {
					name := inst.Label
					if name == "" {
						name = fmt.Sprintf("linode-%d", inst.ID)
					}
					syncedSubs = append(syncedSubs, collector.SyncedSubscription{
						ExternalKey:     fmt.Sprintf("linode:%d", inst.ID),
						Name:            name,
						Category:        "vps",
						Vendor:          "linode",
						Currency:        "USD",
						BillingCycle:    "monthly",
						NextRenewalDate: nextMonthlyFromCreated(inst.Created, now),
						AutoRenew:       true,
						LinkedEntity:    name,
					})
				}
			}
		} else {
			warnings = append(warnings, "instances: "+err.Error())
		}
	}
	return &collector.CollectResult{
		Category:      "cloud",
		Summary:       fmt.Sprintf("Linode balance %.2f USD, MTD %.2f USD", bal, resp.BalanceUninvoiced),
		Cloud:         &collector.CloudResult{Balance: bal, MTDSpend: resp.BalanceUninvoiced, Currency: "USD"},
		Subscriptions: syncedSubs,
		Warnings:      warnings,
	}, nil
}

// --- Hetzner Cloud ---

type Hetzner struct {
	Client  *http.Client
	BaseURL string
}

func NewHetzner() *Hetzner {
	return &Hetzner{Client: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://api.hetzner.cloud"}
}

func (h *Hetzner) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider: "hetzner", DisplayName: "Hetzner", Category: "cloud",
		Description: "Estimated monthly EUR spend · Active server cycle sync",
		DescZh:      "按在用服务器估算月费 · 自动同步实例账期",
		Capabilities: collector.ProviderCapabilities{
			HasBalance:          false,
			MTDDedupsSyncedSubs: true,
		},
		Fields: []collector.FieldSchema{
			{Key: "api_token", Label: "Project API Token (Read-Only)", LabelZh: "项目只读 API Token", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
			{Key: "sync_instances", Label: "Sync Active Servers", LabelZh: "自动同步在用服务器", Type: "bool", Default: true, Section: "options"},
		},
	}
}

func (h *Hetzner) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	tok := strings.TrimSpace(secrets["api_token"])
	if tok == "" {
		return nil, fmt.Errorf("hetzner api_token is required")
	}
	raw, err := bearerGet(ctx, h.Client, strings.TrimRight(h.BaseURL, "/")+"/v1/servers?per_page=50", tok)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Servers []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Created    string `json:"created"`
			Datacenter struct {
				Location struct {
					Name string `json:"name"`
				} `json:"location"`
			} `json:"datacenter"`
			ServerType struct {
				Name   string `json:"name"`
				Prices []struct {
					Location     string `json:"location"`
					PriceMonthly struct {
						Gross string `json:"gross"`
					} `json:"price_monthly"`
				} `json:"prices"`
			} `json:"server_type"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	var total float64
	var services []db.CloudServiceCost
	var syncedSubs []collector.SyncedSubscription
	syncInst := collector.CfgBool(cfg, "sync_instances", true)
	now := time.Now().UTC()
	for _, s := range resp.Servers {
		loc := s.Datacenter.Location.Name
		var price float64
		for _, p := range s.ServerType.Prices {
			v, _ := strconv.ParseFloat(p.PriceMonthly.Gross, 64)
			if v <= 0 {
				continue
			}
			if p.Location == loc {
				price = v
				break
			}
			if price == 0 {
				price = v
			}
		}
		total += price
		services = append(services, db.CloudServiceCost{
			Service:  fmt.Sprintf("%s (%s)", s.Name, s.ServerType.Name),
			Amount:   price,
			Currency: "EUR",
		})
		if syncInst {
			extKey := fmt.Sprintf("server:%d", s.ID)
			if s.ID == 0 {
				extKey = "server:" + s.Name
			}
			syncedSubs = append(syncedSubs, collector.SyncedSubscription{
				ExternalKey:     extKey,
				Name:            fmt.Sprintf("%s (%s)", s.Name, s.ServerType.Name),
				Category:        "vps",
				Vendor:          "hetzner",
				Currency:        "EUR",
				Amount:          price,
				BillingCycle:    "monthly",
				NextRenewalDate: nextMonthlyFromCreated(s.Created, now),
				AutoRenew:       true,
				LinkedEntity:    s.Name,
			})
		}
	}
	return &collector.CollectResult{
		Category:      "cloud",
		Summary:       fmt.Sprintf("Hetzner est. %.2f EUR/mo (%d servers)", total, len(resp.Servers)),
		Cloud:         &collector.CloudResult{MTDSpend: total, Currency: "EUR", Services: services},
		Subscriptions: syncedSubs,
	}, nil
}

func nextMonthlyFromCreated(created string, now time.Time) string {
	day := now.Day()
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		day = t.Day()
	} else if len(created) >= 10 {
		if t, err := time.Parse("2006-01-02", created[:10]); err == nil {
			day = t.Day()
		}
	}
	clamp := func(y int, m time.Month, d int) time.Time {
		last := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
		if d > last {
			d = last
		}
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	cand := clamp(now.Year(), now.Month(), day)
	if !cand.After(today) {
		cand = clamp(now.Year(), now.Month()+1, day)
	}
	return cand.Format("2006-01-02")
}

func bearerGet(ctx context.Context, client *http.Client, url, token string) ([]byte, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), token))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), token), 300))
	}
	return raw, nil
}
