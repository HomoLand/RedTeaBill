package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	promcol "github.com/HomoLand/RedTeaBill/internal/collector/prometheus"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
)

// SeedDemoData populates realistic sample FinOps data for live demos when DB is empty.
// It is strictly idempotent and never overwrites existing user or subscription data.
func (s *Server) SeedDemoData(ctx context.Context) error {
	userCount, err := s.Store.CountUsers(ctx)
	if err != nil {
		return err
	}
	if userCount > 0 {
		slog.Info("demo seed skipped: database already initialized")
		return nil
	}

	// Demo admin credentials: admin / redteabill123
	if err := s.Auth.BootstrapAdmin(ctx, "admin", "redteabill123"); err != nil {
		return err
	}
	adminUser, err := s.Store.GetUserByUsername(ctx, "admin")
	if err != nil || adminUser == nil {
		return err
	}
	uid := adminUser.ID
	_ = s.Store.SetUserSetting(ctx, uid, "display_currency", "CNY", false)
	_ = s.Store.SetUserSetting(ctx, uid, "accounting_currency", "CNY", false)
	_ = s.Store.SetUserSetting(ctx, uid, "base_currency", "CNY", false)
	_ = s.Store.SetUserSetting(ctx, uid, "monthly_budget", "1600.00", false)
	_ = s.Store.SetUserSetting(ctx, uid, "monthly_budget_currency", "CNY", false)

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	day := func(offset int) string {
		return now.AddDate(0, 0, offset).Format("2006-01-02")
	}

	// 1. Seed 10 realistic subscriptions (including 3 expiring <=7d, 3 in 9-24d, and 3 VPS w/ traffic quotas)
	subs := []*db.Subscription{
		{
			Name: "GreenCloud Tokyo JP", Category: "vps", Vendor: "greencloudvps",
			BillingType: "fixed", Currency: "USD", Amount: 25, BillingCycle: "annual",
			NextRenewalDate: day(4), AutoRenew: false, Status: "active",
			LinkedEntity: "jp-tyo-01", TrafficQuotaGB: 1000, TrafficResetDay: 15, TrafficMode: "both",
			Tags: []string{"homelab", "jp", "proxy"}, Notes: "Softbank线路 2C2G",
		},
		{
			Name: "GGY Hong Kong Edge", Category: "vps", Vendor: "ggy",
			BillingType: "fixed", Currency: "CNY", Amount: 68, BillingCycle: "monthly",
			NextRenewalDate: day(12), AutoRenew: true, Status: "active",
			LinkedEntity: "hk-edge-02", TrafficQuotaGB: 800, TrafficResetDay: 1, TrafficMode: "both",
			Tags: []string{"edge", "hk"}, Notes: "K3s edge gateway node",
		},
		{
			Name: "Hetzner Falkenstein", Category: "vps", Vendor: "hetzner",
			BillingType: "fixed", Currency: "EUR", Amount: 4.51, BillingCycle: "monthly",
			NextRenewalDate: day(21), AutoRenew: true, Status: "active",
			LinkedEntity: "de-fsn-01", TrafficQuotaGB: 2000, TrafficResetDay: 1, TrafficMode: "tx",
			Tags: []string{"eu", "backup"}, Notes: "Offsite BorgBackup & monitoring",
		},
		{
			Name: "redteabill.dev", Category: "domain", Vendor: "cloudflare",
			BillingType: "fixed", Currency: "USD", Amount: 12.18, BillingCycle: "annual",
			NextRenewalDate: day(6), AutoRenew: true, Status: "active",
			LinkedEntity: "redteabill.dev", Tags: []string{"domain", "prod"}, Notes: "Primary demo domain",
		},
		{
			Name: "homelab.org", Category: "domain", Vendor: "spaceship",
			BillingType: "fixed", Currency: "USD", Amount: 9.88, BillingCycle: "annual",
			NextRenewalDate: day(24), AutoRenew: true, Status: "active",
			LinkedEntity: "homelab.org", Tags: []string{"domain", "internal"},
		},
		{
			Name: "Claude Pro", Category: "ai_member", Vendor: "Anthropic",
			BillingType: "fixed", Currency: "USD", Amount: 20, BillingCycle: "monthly",
			NextRenewalDate: day(2), AutoRenew: true, Status: "active",
			Tags: []string{"ai", "coding"},
		},
		{
			Name: "ChatGPT Plus", Category: "ai_member", Vendor: "OpenAI",
			BillingType: "fixed", Currency: "USD", Amount: 20, BillingCycle: "monthly",
			NextRenewalDate: day(16), AutoRenew: true, Status: "active",
			Tags: []string{"ai", "daily"},
		},
		{
			Name: "中国电信千兆宽带", Category: "telecom", Vendor: "China Telecom",
			BillingType: "fixed", Currency: "CNY", Amount: 199, BillingCycle: "monthly",
			NextRenewalDate: day(9), AutoRenew: true, Status: "active",
			LinkedEntity: "broadband-home", Tags: []string{"isp", "home"}, Notes: "1000M 下行 / 100M 上行，公网 IPv4",
		},
		{
			Name: "Apple One Premier", Category: "media", Vendor: "Apple",
			BillingType: "fixed", Currency: "HKD", Amount: 228, BillingCycle: "monthly",
			NextRenewalDate: day(27), AutoRenew: true, Status: "active",
			Tags: []string{"family", "icloud"},
		},
		{
			Name: "PVE 服务器硬件摊销 (36m)", Category: "hardware", Vendor: "Minisforum / Intel",
			BillingType: "prepaid", Currency: "CNY", Amount: 5400, BillingCycle: "custom", CustomCycleMonths: 36,
			NextRenewalDate: day(180), AutoRenew: false, Status: "active",
			LinkedEntity: "pve-node-01", Tags: []string{"homelab", "capex"}, Notes: "按 36 个月折旧摊销至月度成本",
		},
	}

	var vpsIDs []string
	for _, sub := range subs {
		sub.UserID = uid
		if err := s.Store.CreateSubscription(ctx, sub); err != nil {
			return err
		}
		if sub.Category == "vps" {
			vpsIDs = append(vpsIDs, sub.ID)
		}
	}

	// Seed 5 realistic actual bills (with locked historical settlement FX rates)
	demoBills := []*db.Bill{
		{
			SubscriptionID: subs[0].ID, Title: "GreenCloud Tokyo JP 黑五续费", Vendor: "greencloudvps", Category: "vps",
			PaidDate: day(-14), PeriodStart: now.AddDate(-1, 0, 4).Format("2006-01-02"), PeriodEnd: subs[0].NextRenewalDate,
			ListAmount: 25, DiscountAmount: 5, PaidAmount: 20, Currency: "USD",
			BaseAmount: 146.40, BaseCurrency: "CNY", FXRate: 7.32, FXSource: "manual", PromoNote: "BF20", Notes: "黑五折扣码减免 $5，按实扣汇率锁定 (Demo)",
		},
		{
			SubscriptionID: subs[5].ID, Title: "Claude Pro 本月实付", Vendor: "Anthropic", Category: "ai_member",
			PaidDate: day(-28), PeriodStart: now.AddDate(0, -1, 2).Format("2006-01-02"), PeriodEnd: subs[5].NextRenewalDate,
			ListAmount: 20, DiscountAmount: 0, PaidAmount: 20, Currency: "USD",
			BaseAmount: 144.80, BaseCurrency: "CNY", FXRate: 7.24, FXSource: "auto", Notes: "自动扣款实付 (Demo)",
		},
		{
			SubscriptionID: subs[3].ID, Title: "redteabill.dev 年付续费", Vendor: "cloudflare", Category: "domain",
			PaidDate: day(-5), PeriodStart: now.AddDate(-1, 0, 6).Format("2006-01-02"), PeriodEnd: subs[3].NextRenewalDate,
			ListAmount: 12.18, DiscountAmount: 0, PaidAmount: 12.18, Currency: "USD",
			BaseAmount: 88.43, BaseCurrency: "CNY", FXRate: 7.26, FXSource: "auto", Notes: "Cloudflare 成本价续费 (Demo)",
		},
		{
			SubscriptionID: subs[7].ID, Title: "中国电信千兆宽带", Vendor: "China Telecom", Category: "telecom",
			PaidDate: day(-3), PeriodStart: now.AddDate(0, -1, 9).Format("2006-01-02"), PeriodEnd: subs[7].NextRenewalDate,
			ListAmount: 199, DiscountAmount: 20, PaidAmount: 179, Currency: "CNY",
			BaseAmount: 179.00, BaseCurrency: "CNY", FXRate: 1.0, FXSource: "auto", PromoNote: "翼支付立减", Notes: "话费券立减 20 元 (Demo)",
		},
		{
			SubscriptionID: "", Title: "域名隐私与 SSL 证书续购", Vendor: "Namecheap", Category: "domain",
			PaidDate: day(-1), ListAmount: 68, DiscountAmount: 10, PaidAmount: 58, Currency: "CNY",
			BaseAmount: 58.00, BaseCurrency: "CNY", FXRate: 1.0, FXSource: "auto", PromoNote: "新客券", Notes: "单次独立账单 (Demo)",
		},
	}
	for _, b := range demoBills {
		b.UserID = uid
		_ = s.Store.CreateBill(ctx, b)
	}

	// 2. Seed 8 multi-account Data Sources (disabled so background scheduler won't overwrite demo snapshots)
	makeSource := func(name, provider, category, cfgJSON string, secrets map[string]string) string {
		enc, _ := s.Cipher.EncryptMap(secrets)
		ds := &db.DataSource{
			UserID:              uid,
			Name:                name,
			Provider:            provider,
			Category:            category,
			Enabled:             false,
			SyncIntervalMinutes: 60,
			ConfigJSON:          cfgJSON,
			SecretsEnc:          enc,
		}
		_ = s.Store.CreateDataSource(ctx, ds)
		_ = s.Store.UpdateDataSourceSyncResult(ctx, uid, ds.ID, "ok", "", 0)
		return ds.ID
	}

	awsID := makeSource("AWS Production (us-east-1)", "aws", "cloud",
		`{"region":"us-east-1","enable_cost_explorer":true}`,
		map[string]string{"access_key_id": "AKIAIOSFODNN7DEMO", "secret_access_key": "aws-secret-demo-9f2a"})
	aliCNID := makeSource("阿里云 · 国内主账号", "aliyun", "cloud",
		`{"site":"cn","include_traffic_packages":true}`,
		map[string]string{"access_key_id": "LTAI5tDemoCN88a1", "access_key_secret": "aliyun-cn-secret-demo"})
	aliIntlID := makeSource("阿里云 · 国际站 SG", "aliyun", "cloud",
		`{"site":"intl","include_traffic_packages":true}`,
		map[string]string{"access_key_id": "LTAI5tDemoSG44b2", "access_key_secret": "aliyun-sg-secret-demo"})
	txID := makeSource("腾讯云 · 华东与轻量", "tencent", "cloud",
		`{"enable_lighthouse":true,"lighthouse_regions":"ap-shanghai,ap-hongkong"}`,
		map[string]string{"secret_id": "AKIDDemoTencent3c1", "secret_key": "tencent-secret-demo"})
	gcpID := makeSource("GCP · Homelab Free Tier", "gcp", "cloud",
		`{"billing_table":"homelab.billing.gcp_billing_export_v1_DEMO","currency":"USD","promo_credit_total":300}`,
		map[string]string{"service_account_json": `{"client_email":"demo@homelab.iam.gserviceaccount.com","project_id":"homelab"}`})
	cfID := makeSource("Cloudflare Main", "cloudflare", "cloud",
		`{"account_id":"demo-cf-account-01","account_name":"Homelab CF"}`,
		map[string]string{"api_token": "cf-token-demo-7e31"})
	vfID := makeSource("Crunchbits · VirtFusion", "virtfusion", "vps_panel",
		`{"panel_url":"https://panel.demo.example.com","sync_instances":false}`,
		map[string]string{"api_token": "vf-token-demo-5a22"})
	oaID := makeSource("OpenAI API", "openai", "ai",
		`{"credit_budget":0,"base_url":"https://api.openai.com"}`,
		map[string]string{"admin_api_key": "sk-admin-demo-11aa"})
	orID := makeSource("OpenRouter 主账号", "openrouter", "ai", `{}`,
		map[string]string{"api_key": "sk-or-v1-demo-88af"})
	dsID := makeSource("DeepSeek API", "deepseek", "ai", `{}`,
		map[string]string{"api_key": "sk-ds-demo-41bc"})
	sfID := makeSource("SiliconFlow 硅基流动", "siliconflow", "ai", `{}`,
		map[string]string{"api_key": "sk-sf-demo-29de"})

	// 3. Cloud Snapshots
	awsSvcs, _ := json.Marshal([]db.CloudServiceCost{
		{Service: "Amazon EC2", Amount: 18.40, Currency: "USD"},
		{Service: "Amazon S3", Amount: 4.15, Currency: "USD"},
		{Service: "Amazon Route 53", Amount: 1.50, Currency: "USD"},
	})
	_ = s.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: uid, SourceID: awsID, Provider: "aws", AccountName: "AWS Production (us-east-1)",
		Balance: 0, MTDSpend: 24.05, Currency: "USD",
		ServicesJSON: string(awsSvcs), ExtraJSON: `{"source_api":"cost_explorer"}`, SyncedAt: nowStr,
	})

	aliCNSvcs, _ := json.Marshal([]db.CloudServiceCost{
		{Service: "云服务器 ECS", Amount: 86.20, Currency: "CNY"},
		{Service: "对象存储 OSS", Amount: 14.50, Currency: "CNY"},
		{Service: "云数据传输 CDT", Amount: 8.80, Currency: "CNY"},
	})
	_ = s.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: uid, SourceID: aliCNID, Provider: "aliyun", AccountName: "阿里云 · 国内主账号",
		Balance: 520.00, CashBalance: 220.00, CreditBalance: 300.00, CreditsApplied: 48.50, MTDSpend: 109.50, Currency: "CNY",
		ServicesJSON: string(aliCNSvcs), TrafficRemainingGB: 142.5, TrafficTotalGB: 200,
		ExtraJSON: `{"site":"cn","credit_expires_at":"` + day(45) + `"}`, SyncedAt: nowStr,
	})

	aliIntlSvcs, _ := json.Marshal([]db.CloudServiceCost{
		{Service: "Simple Application Server", Amount: 4.50, Currency: "USD"},
		{Service: "OSS", Amount: 0.85, Currency: "USD"},
	})
	_ = s.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: uid, SourceID: aliIntlID, Provider: "aliyun", AccountName: "阿里云 · 国际站 SG",
		Balance: 42.30, MTDSpend: 5.35, Currency: "USD",
		ServicesJSON: string(aliIntlSvcs), ExtraJSON: `{"site":"intl"}`, SyncedAt: nowStr,
	})

	txSvcs, _ := json.Marshal([]db.CloudServiceCost{
		{Service: "轻量应用服务器 Lighthouse", Amount: 45.00, Currency: "CNY"},
		{Service: "对象存储 COS", Amount: 6.40, Currency: "CNY"},
	})
	_ = s.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: uid, SourceID: txID, Provider: "tencent", AccountName: "腾讯云 · 华东与轻量",
		Balance: 548.20, MTDSpend: 51.40, Currency: "CNY",
		ServicesJSON: string(txSvcs), TrafficRemainingGB: 712.0, TrafficTotalGB: 1024.0,
		ExtraJSON: `{}`, SyncedAt: nowStr,
	})

	// 4. GCP & Cloudflare Cloud Snapshots + auto-synced plan subscription
	gcpSvcs, _ := json.Marshal([]db.CloudServiceCost{
		{Service: "Compute Engine", Amount: 0, Currency: "USD"},
	})
	_ = s.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: uid, SourceID: gcpID, Provider: "gcp", AccountName: "GCP · Homelab Free Tier",
		Balance: 185.00, CashBalance: 0, CreditBalance: 185.00, CreditsApplied: 34.20, MTDSpend: 0.00, Currency: "USD",
		ServicesJSON: string(gcpSvcs), ExtraJSON: `{"promo_credit_total":300}`, SyncedAt: nowStr,
	})
	cfSvcs, _ := json.Marshal([]db.CloudServiceCost{
		{Service: "homelab.org · Pro Website", Amount: 20.00, Currency: "USD"},
	})
	_ = s.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: uid, SourceID: cfID, Provider: "cloudflare", AccountName: "Cloudflare Main",
		Balance: 0, MTDSpend: 20.00, Currency: "USD",
		ServicesJSON: string(cfSvcs), ExtraJSON: `{"account_id":"demo-cf-account-01"}`, SyncedAt: nowStr,
	})
	_ = s.Store.UpsertSyncedSubscription(ctx, &db.Subscription{
		UserID: uid, Name: "homelab.org · Pro Website", Category: "cloud_fixed", Vendor: "Cloudflare",
		BillingType: "fixed", Currency: "USD", Amount: 20.00, BillingCycle: "monthly",
		NextRenewalDate: day(18), AutoRenew: true, Status: "active",
		LinkedEntity: "homelab.org", Tags: []string{"cloudflare", "cdn"},
		Notes: "Synced from Cloudflare billing API (Demo)", ExternalRef: "source:" + cfID + ":sub:demo-pro",
	})

	// 5. Domain Records (RDAP & Registrar)
	domains := []*db.DomainRecord{
		{UserID: uid, SourceID: cfID, Domain: "redteabill.dev", Registrar: "cloudflare", ExpiresAt: day(6) + "T00:00:00Z", AutoRenew: true, StatusJSON: `["clientTransferProhibited"]`, SourceType: "cloudflare", SyncedAt: nowStr},
		{UserID: uid, SourceID: "", Domain: "homelab.org", Registrar: "spaceship", ExpiresAt: day(24) + "T00:00:00Z", AutoRenew: true, StatusJSON: `["clientTransferProhibited"]`, SourceType: "spaceship", SyncedAt: nowStr},
		{UserID: uid, SourceID: "", Domain: "my-nas.xyz", Registrar: "dynadot", ExpiresAt: day(118) + "T00:00:00Z", AutoRenew: false, StatusJSON: `["ok"]`, SourceType: "dynadot", SyncedAt: nowStr},
		{UserID: uid, SourceID: "", Domain: "edge-cdn.net", Registrar: "Porkbun LLC", ExpiresAt: day(245) + "T00:00:00Z", AutoRenew: true, StatusJSON: `["clientTransferProhibited"]`, SourceType: "rdap", SyncedAt: nowStr},
	}
	for _, dom := range domains {
		_ = s.Store.UpsertDomainRecord(ctx, dom)
	}

	// 6. AI API Credit Snapshots
	_ = s.Store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: uid, SourceID: oaID, Provider: "openai", AccountName: "OpenAI API",
		RemainingBalance: 0, TotalUsage: 18.60, Currency: "USD", ExtraJSON: `{"usage_only":true,"mtd_cost":18.6,"credit_budget":0}`, SyncedAt: nowStr,
	})
	_ = s.Store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: uid, SourceID: orID, Provider: "openrouter", AccountName: "OpenRouter 主账号",
		RemainingBalance: 36.40, TotalUsage: 63.60, Currency: "USD", ExtraJSON: `{"total_credits":100}`, SyncedAt: nowStr,
	})
	_ = s.Store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: uid, SourceID: dsID, Provider: "deepseek", AccountName: "DeepSeek API",
		RemainingBalance: 142.80, TotalUsage: 57.20, Currency: "CNY", ExtraJSON: `{"is_available":true}`, SyncedAt: nowStr,
	})
	_ = s.Store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: uid, SourceID: sfID, Provider: "siliconflow", AccountName: "SiliconFlow 硅基流动",
		RemainingBalance: 58.50, TotalUsage: 41.50, Currency: "CNY", ExtraJSON: `{}`, SyncedAt: nowStr,
	})

	// 7. Homelab Electricity (tiered PromQL snapshot + actual bills)
	tariff := s.GetElectricityTariff(ctx, uid)
	elecKWh := 296.4
	elecCost, _ := promcol.CalculateElectricityCost(elecKWh, tariff)
	s.setUserElecState(uid, func(st *userElecState) {
		st.lastKWh = elecKWh
		st.lastAt = nowStr
		st.lastErr = ""
		st.staleReason = ""
	})

	for _, m := range []struct {
		offset int
		dayNum int
		kwh    float64
		amt    float64
		notes  string
	}{
		{0, 20, 296.4, round2(elecCost), "当月机房估算 (Demo)"},
		{-1, 15, 281.0, 149.17, "上月国家电网实付"},
		{-2, 15, 312.5, 167.13, "前月空调叠加峰谷"},
	} {
		t := now.AddDate(0, m.offset, 0)
		ym := t.Format("2006-01")
		paidDate := ym + "-" + day(0)[8:10]
		if m.offset < 0 {
			paidDate = ym + "-15"
		}
		_ = s.Store.CreateBill(ctx, &db.Bill{
			UserID:       uid,
			Title:        "机房电费 (" + ym + ")",
			Vendor:       "国家电网",
			Category:     "electricity",
			PaidDate:     paidDate,
			ListAmount:   m.amt,
			PaidAmount:   m.amt,
			Currency:     "CNY",
			BaseCurrency: "CNY",
			FXRate:       1.0,
			BaseAmount:   m.amt,
			FXSource:     "auto",
			UsageKWh:     m.kwh,
			Notes:        m.notes,
		})
	}

	// 8. VPS Traffic Snapshots matching the 3 VPS subscriptions + Prometheus node resource & capacity snapshots
	f64 := func(v float64) *float64 { return &v }
	promDemoCfg := promcol.DefaultConfig()
	promDemoCfg.Enabled = true
	promDemoCfg.URL = "http://127.0.0.1:19090"
	promDemoCfg.AuthType = "none"
	if promBytes, err := json.Marshal(promDemoCfg); err == nil {
		_ = s.Store.SetUserSetting(ctx, uid, "prometheus_config", string(promBytes), false)
	}
	if len(vpsIDs) >= 3 {
		ps, pe, _ := promcol.BillingCycleWindow(15, now)
		_ = s.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
			UserID: uid, SubscriptionID: vpsIDs[0], NodeName: "jp-tyo-01",
			UsedGB: 884.0, QuotaGB: 1000.0, PercentUsed: 88.4,
			PeriodStart: ps.Format("2006-01-02"), PeriodEnd: pe.Format("2006-01-02"), SyncedAt: nowStr,
		})
		ps2, pe2, _ := promcol.BillingCycleWindow(1, now)
		_ = s.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
			UserID: uid, SubscriptionID: vpsIDs[1], NodeName: "hk-edge-02",
			UsedGB: 496.8, QuotaGB: 800.0, PercentUsed: 62.1,
			PeriodStart: ps2.Format("2006-01-02"), PeriodEnd: pe2.Format("2006-01-02"), SyncedAt: nowStr,
		})
		_ = s.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
			UserID: uid, SubscriptionID: vpsIDs[2], NodeName: "de-fsn-01",
			UsedGB: 492.0, QuotaGB: 2000.0, PercentUsed: 24.6,
			PeriodStart: ps2.Format("2006-01-02"), PeriodEnd: pe2.Format("2006-01-02"), SyncedAt: nowStr,
		})
		s.saveNodeResourceSnapshots(ctx, uid, map[string]NodeResourceSnapshot{
			vpsIDs[0]: {
				Node: "jp-tyo-01", CPUAvg7dPct: f64(18.4), MemAvg7dPct: f64(41.2), DiskUsedPct: f64(32.5),
				CPUCores: f64(2), MemTotalGB: f64(2.0), DiskTotalGB: f64(40.0), Status: "ok", SyncedAt: nowStr,
			},
			vpsIDs[1]: {
				Node: "hk-edge-02", CPUAvg7dPct: f64(54.6), MemAvg7dPct: f64(61.8), DiskUsedPct: f64(48.2),
				CPUCores: f64(4), MemTotalGB: f64(8.0), DiskTotalGB: f64(160.0), Status: "ok", SyncedAt: nowStr,
			},
			vpsIDs[2]: {
				Node: "de-fsn-01", CPUAvg7dPct: f64(6.2), MemAvg7dPct: f64(22.4), DiskUsedPct: f64(71.3),
				CPUCores: f64(4), MemTotalGB: f64(8.0), DiskTotalGB: f64(2048.0), Status: "ok", SyncedAt: nowStr,
			},
		})
		_ = s.Store.ReplacePanelTrafficSnapshots(ctx, uid, vfID, []db.PanelTrafficSnapshot{
			{
				UserID: uid, SourceID: vfID, Provider: "virtfusion", AccountName: "Crunchbits · VirtFusion",
				ServerID: "101", ServerName: "crunchbits-us-01", Hostname: "us-spokane-01",
				UsedGB: 1420.0, QuotaGB: 4000.0, PercentUsed: 35.5,
				PeriodStart: ps2.Format("2006-01-02"), PeriodEnd: pe2.Format("2006-01-02"), SyncedAt: nowStr,
			},
		})
	}

	// 8b. Seed 3 pending EntryDraft items (Telegram / Bulk Import / MCP)
	demoDrafts := []*db.EntryDraft{
		{
			UserID: uid, Source: "telegram", Status: "pending", Title: "RackNerd Los Angeles DC-02", Action: "create_subscription_and_bill",
			PayloadJSON: `{"action":"create_subscription_and_bill","name":"RackNerd Los Angeles DC-02","category":"vps","vendor":"RackNerd","currency":"USD","amount":17.88,"paid_amount":17.88,"billing_cycle":"annual","paid_date":"` + day(0) + `","next_renewal_date":"` + day(365) + `"}`,
			Note:        "Telegram 截图识别 · 待确认入账",
		},
		{
			UserID: uid, Source: "import", Status: "pending", Title: "Cloudflare Registrar 续费账单", Action: "add_bill",
			PayloadJSON: `{"action":"add_bill","name":"Cloudflare Registrar 续费账单","title":"Cloudflare Registrar 续费账单","category":"domain","vendor":"Cloudflare","currency":"USD","paid_amount":10.44,"paid_date":"` + day(-1) + `"}`,
			Note:        "批量账单清洗 (alipay-2026-12.csv)",
		},
		{
			UserID: uid, Source: "mcp", Status: "pending", Title: "Cursor Pro", Action: "create_subscription",
			PayloadJSON: `{"action":"create_subscription","name":"Cursor Pro","category":"ai_member","vendor":"Cursor","currency":"USD","amount":20,"billing_cycle":"monthly","next_renewal_date":"` + day(30) + `"}`,
			Note:        "由外部 Agent 通过 MCP 暂存",
		},
	}
	for _, dr := range demoDrafts {
		_ = s.Store.CreateEntryDraft(ctx, dr)
	}

	// 9. Historical 11 months of spend trend (plus current month rolled up live)
	pastMonths := []struct {
		fixed, cloud, elec float64
	}{
		{740, 260, 128}, {740, 310, 134}, {760, 280, 140}, {790, 360, 152},
		{810, 420, 168}, {820, 390, 195}, {840, 460, 218}, {840, 510, 246},
		{860, 430, 189}, {880, 395, 162}, {885, 370, 149},
	}
	for i, pm := range pastMonths {
		offset := -(len(pastMonths) - i)
		month := now.AddDate(0, offset, 0).Format("2006-01")
		_ = s.Store.UpsertMonthlySpend(ctx, &db.MonthlySpendHistory{
			UserID: uid, Month: month, Currency: "CNY",
			FixedAmount: pm.fixed, CloudAmount: pm.cloud, ElectricityAmount: pm.elec,
			TotalAmount: round2(pm.fixed + pm.cloud + pm.elec),
		})
	}
	s.RollupCurrentMonth(ctx, uid)

	// 10. Demo Notification Channel (disabled) & Alert Logs
	tgEnc, _ := s.Cipher.EncryptMap(map[string]string{"bot_token": "000000000:AAHdemoTokenOnlyForPreview"})
	tgCh := &db.NotificationChannel{
		UserID: uid, Name: "Homelab Telegram Bot (Demo)", Type: "telegram", Enabled: false,
		ConfigJSON: `{"chat_id":"-1001234567890"}`, SecretsEnc: tgEnc,
	}
	_ = s.Store.CreateNotificationChannel(ctx, tgCh)
	_ = s.Store.UpdateNotificationChannelTest(ctx, uid, tgCh.ID, "ok", "")

	today := now.Format("2006-01-02")
	_ = s.Store.InsertAlertLog(ctx, &db.AlertLog{
		UserID: uid, RuleType: "vps_traffic_high", EntityKey: "demo:jp-tyo-01", DedupDate: today,
		Severity: "warning", Title: "VPS traffic high: jp-tyo-01 (88.4%)",
		Message: "Node jp-tyo-01 used 884.0 / 1000.0 GB (88.4% >= 85%)\n\nAI 归因：当前节点 CPU/内存负载平稳（18.4% / 41.2%），高流量主要来自出站转发；建议将部分流量切至 hk-edge-02（62.1%）以避免触发限速。",
		ChannelID: tgCh.ID, Status: "sent",
	})
	_ = s.Store.InsertAlertLog(ctx, &db.AlertLog{
		UserID: uid, RuleType: "expiry_reminder", EntityKey: "demo:claude-pro", DedupDate: today,
		Severity: "critical", Title: "Subscription expiring in 2 day(s): Claude Pro",
		Message: "Claude Pro (Anthropic) renews for 20.00 USD",
		ChannelID: tgCh.ID, Status: "sent",
	})
	_ = s.Store.InsertAlertLog(ctx, &db.AlertLog{
		UserID: uid, RuleType: "cloud_low_balance", EntityKey: "demo:aliyun-intl", DedupDate: today,
		Severity: "warning", Title: "阿里国际站余额偏低: 42.30 USD",
		Message: "阿里云 · 国际站 SG 当前余额 42.30 USD，低于预警阈值，请及时关注账单与续费",
		ChannelID: tgCh.ID, Status: "sent",
	})

	// 11. Demo AI Assistant config (reusing DeepSeek demo source) & cached Cost Insights report
	// InsightsSchedule is "manual" so DEMO_MODE never makes scheduled outbound calls with placeholder keys.
	demoScopes := llm.DefaultInsightsScopes()
	demoLLMCfg := llm.Config{
		Enabled:              true,
		Provider:             "openai",
		BaseURL:              "https://api.deepseek.com/v1",
		Model:                "deepseek-chat",
		SourceID:             dsID,
		SupportsVision:       true,
		SmartEntryEnabled:    true,
		InsightsEnabled:      true,
		InsightsSchedule:     "manual",
		InsightsLang:         "zh",
		InsightsScopes:       &demoScopes,
		DigestEnabled:        false,
		DigestSchedule:       "monthly",
		DigestLang:           "zh",
		RenewalAdviceEnabled:    true,
		PromQLAssistEnabled:     true,
		QAEnabled:               true,
		AlertAttributionEnabled: true,
		TelegramBotEnabled:      true,
		TelegramChannelID:       tgCh.ID,
	}
	if llmBytes, err := json.Marshal(demoLLMCfg); err == nil {
		_ = s.Store.SetUserSetting(ctx, uid, "llm_config", string(llmBytes), false)
	}
	demoReport := llm.CostInsightsReport{
		Summary:                "本月固定支出与多云消耗整体可控，但 AI 会员存在功能重叠，且欧洲备份节点流量利用率偏低，建议先复核这两项，约可省下 44 瓶红茶/月。",
		HealthScore:            78,
		PotentialMonthlySaving: 176.50,
		Currency:               "CNY",
		Highlights: []string{
			"jp-tyo-01 流量已达 88.4%，接近月度上限",
			"Claude Pro 与 ChatGPT Plus 同时在订",
			"公有云尚有 ¥300 与 $185 赠金可用",
		},
		Recommendations: []llm.CostInsightItem{
			{
				ID:                     "rec-1",
				Severity:               "high",
				Category:               "redundancy",
				Title:                  "AI 编程/日常会员双开，可考虑合并保留主力",
				Summary:                "同时订阅 Claude Pro 与 ChatGPT Plus。",
				Evidence:               "Claude Pro（US$20/月，2 天后续费）与 ChatGPT Plus（US$20/月）合计约 ¥288/月，若日常仅高频使用其一，另一项存在明显重叠。",
				Action:                 "续费前评估近 30 天使用频率，若仅做备份可暂停其中一个或改用按量 API。",
				EstimatedMonthlySaving: 142.00,
				RelatedTargets:         []string{"Claude Pro", "ChatGPT Plus"},
			},
			{
				ID:                     "rec-2",
				Severity:               "medium",
				Category:               "low_utilization",
				Title:                  "Hetzner Falkenstein 流量使用率仅 24.6%",
				Summary:                "月流量余量充裕，可视备份体积评估降配。",
				Evidence:               "当前周期已用 492.0 / 2000.0 GB（24.6%），€4.51/月，仅用于异地备份与监控。",
				Action:                 "若磁盘与内存余量同样充足，可迁移至更小规格或整合进现有欧洲节点。",
				EstimatedMonthlySaving: 34.50,
				RelatedTargets:         []string{"Hetzner Falkenstein"},
			},
			{
				ID:                     "rec-3",
				Severity:               "medium",
				Category:               "cost_anomaly",
				Title:                  "GreenCloud Tokyo JP 流量接近 85% 预警线",
				Summary:                "当前周期已用 884.0 / 1000.0 GB（88.4%）。",
				Evidence:               "距离下次重置日仍有一段窗口，继续保持当前速率可能触发限速或超额计费。",
				Action:                 "核查高流量来源并分流至 GGY Hong Kong Edge（当前 62.1%）或 Crunchbits（35.5%）。",
				EstimatedMonthlySaving: 0,
				RelatedTargets:         []string{"GreenCloud Tokyo JP"},
			},
			{
				ID:                     "rec-4",
				Severity:               "low",
				Category:               "credit_management",
				Title:                  "优先消化阿里云与 GCP 可用赠金",
				Summary:                "云账户账上仍有较多未用代金券与赠金。",
				Evidence:               "阿里云国内账号含 ¥300.00 赠金（本月已抵扣 ¥48.50），GCP 尚有 $185.00 赠金。",
				Action:                 "确认赠金有效期，短期测试与轻量对象存储优先部署在有赠金的账号上。",
				EstimatedMonthlySaving: 0,
				RelatedTargets:         []string{"阿里云 · 国内主账号", "GCP · Homelab Free Tier"},
			},
		},
		GeneratedAt: nowStr,
		Model:       "deepseek-chat",
		Language:    "zh",
	}
	if repBytes, err := json.Marshal(demoReport); err == nil {
		_ = s.Store.SetUserSetting(ctx, uid, costInsightsSettingKey, string(repBytes), false)
	}

	// 12. Seed disabled demo IMAP inbox + realistic Notice -> Paid -> Confirmed email timeline
	demoInboxEnc, _ := s.Cipher.EncryptMap(map[string]string{"password": "demo-app-password"})
	demoInbox := &db.EmailInbox{
		UserID:              uid,
		Name:                "账单邮箱 (Demo)",
		Host:                "imap.example.com",
		Port:                993,
		UseTLS:              true,
		Username:            "billing@example.com",
		SecretsEnc:          demoInboxEnc,
		Folder:              "INBOX",
		LookbackDays:        7,
		SyncIntervalMinutes: 30,
		Enabled:             false,
		LastSyncAt:          nowStr,
		LastStatus:          "ok",
	}
	_ = s.Store.CreateEmailInbox(ctx, demoInbox)

	demoEmailDraft := &db.EntryDraft{
		UserID:      uid,
		Source:      "email",
		Status:      "pending",
		Title:       "Hetzner Falkenstein",
		Action:      "add_bill",
		PayloadJSON: `{"action":"add_bill","name":"Hetzner Falkenstein","vendor":"hetzner","category":"vps","currency":"EUR","amount":4.51,"paid_amount":4.51,"paid_date":"` + day(-1) + `","period_end":"` + day(29) + `"}`,
		Note:        "#INV-2026-1288 · Confirmed through " + day(29),
	}
	_ = s.Store.CreateEntryDraft(ctx, demoEmailDraft)

	demoEmailMsgs := []*db.EmailMessage{
		{
			UserID: uid, InboxID: demoInbox.ID, MessageID: "<demo-hz-notice@hetzner.com>",
			FromAddr: "billing@hetzner.com", Subject: "Invoice #INV-2026-1288 due soon",
			ReceivedAt: now.AddDate(0, 0, -3).Format(time.RFC3339),
			Stage: "notice", MergeStatus: "merged_into_paid",
			InvoiceKey: "hetzner:inv-2026-1288", InvoiceNumber: "INV-2026-1288",
			Vendor: "hetzner", Amount: 4.51, Currency: "EUR", DueDate: day(2),
			DraftID: demoEmailDraft.ID, NoticeNotified: true,
			Summary: "Hetzner 月度续费待付款通知（已自动合并）",
		},
		{
			UserID: uid, InboxID: demoInbox.ID, MessageID: "<demo-hz-paid@hetzner.com>",
			FromAddr: "billing@hetzner.com", Subject: "Payment received for #INV-2026-1288",
			ReceivedAt: now.AddDate(0, 0, -1).Format(time.RFC3339),
			Stage: "paid", MergeStatus: "merged_from_notice",
			InvoiceKey: "hetzner:inv-2026-1288", InvoiceNumber: "INV-2026-1288",
			Vendor: "hetzner", Amount: 4.51, Currency: "EUR", PaidDate: day(-1),
			DraftID: demoEmailDraft.ID,
			Summary: "已收款 €4.51，已与通知合并生成草稿",
		},
		{
			UserID: uid, InboxID: demoInbox.ID, MessageID: "<demo-hz-conf@hetzner.com>",
			FromAddr: "billing@hetzner.com", Subject: "Service renewed through " + day(29),
			ReceivedAt: now.Add(-6 * time.Hour).Format(time.RFC3339),
			Stage: "confirmed", MergeStatus: "enriched_existing",
			InvoiceKey: "hetzner:inv-2026-1288", InvoiceNumber: "INV-2026-1288",
			Vendor: "hetzner", Amount: 4.51, Currency: "EUR", PaidDate: day(-1),
			DraftID: demoEmailDraft.ID,
			Summary: "续费确认函已补充有效期，未重复建单",
		},
		{
			UserID: uid, InboxID: demoInbox.ID, MessageID: "<demo-gc-notice@greencloudvps.com>",
			FromAddr: "billing@greencloudvps.com", Subject: "Upcoming Renewal Notice #GC-90421",
			ReceivedAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
			Stage: "notice", MergeStatus: "awaiting_payment",
			InvoiceKey: "greencloudvps:gc-90421", InvoiceNumber: "GC-90421",
			Vendor: "greencloudvps", Amount: 25.00, Currency: "USD", DueDate: day(4),
			NoticeNotified: true,
			Summary: "东京节点即将到期，已推送续费提醒",
		},
	}
	for _, em := range demoEmailMsgs {
		_ = s.Store.InsertEmailMessage(ctx, em)
	}

	slog.Info("demo data seeded successfully", "admin_user", "admin", "subscriptions", len(subs), "domains", len(domains))
	return nil
}
