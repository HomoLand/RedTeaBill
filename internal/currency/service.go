package currency

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/db"
)

// DefaultRatesToUSD provides offline fallback FX rates (1 USD = X currency).
var DefaultRatesToUSD = map[string]float64{
	"USD": 1.0,
	"CNY": 7.25,
	"EUR": 0.92,
	"HKD": 7.78,
	"GBP": 0.79,
	"JPY": 154.0,
	"SGD": 1.34,
	"AUD": 1.54,
	"CAD": 1.40,
	"TWD": 32.5,
	"KRW": 1410.0,
	"VND": 25400.0,
	"MYR": 4.45,
	"THB": 34.5,
	"IDR": 15900.0,
	"PHP": 58.0,
	"NZD": 1.70,
	"MOP": 8.02,
	"CHF": 0.88,
	"INR": 84.5,
	"RUB": 100.0,
	"TRY": 34.5,
	"BRL": 5.80,
	"MXN": 20.0,
	"PLN": 4.05,
	"SEK": 10.8,
	"NOK": 11.0,
	"DKK": 6.85,
	"AED": 3.6725,
	"SAR": 3.75,
	"ZAR": 18.0,
	"ARS": 1020.0,
	"NGN": 1550.0,
	"UAH": 41.5,
	"RTB": 1.8125, // 1 USD = 7.25 CNY / 4.00 CNY per bottle of iced black tea
}

const defaultRedTeaPriceCNY = 4.0

// Service manages FX rates, manual overrides, and currency conversion.
type Service struct {
	store      *db.DB
	httpClient *http.Client
	primaryURL string
	backupURL  string

	mu             sync.RWMutex
	rates          map[string]db.ExchangeRate
	redTeaPriceCNY float64
}

// NewService creates a currency service backed by DB with built-in defaults.
func NewService(store *db.DB) *Service {
	s := &Service{
		store:          store,
		httpClient:     &http.Client{Timeout: 10 * time.Second},
		primaryURL:     "https://open.er-api.com/v6/latest/USD",
		backupURL:      "https://api.frankfurter.app/latest?from=USD",
		rates:          make(map[string]db.ExchangeRate, len(DefaultRatesToUSD)),
		redTeaPriceCNY: defaultRedTeaPriceCNY,
	}
	for k, v := range DefaultRatesToUSD {
		s.rates[k] = db.ExchangeRate{Currency: k, RateToUSD: v}
	}
	return s
}

// SeedAndLoad loads persisted rates and seeds defaults if missing.
func (s *Service) SeedAndLoad(ctx context.Context) error {
	if st, ok, err := s.store.GetSetting(ctx, "redtea_unit_price_cny"); err == nil && ok && strings.TrimSpace(st.ValueText) != "" {
		if v, err := strconv.ParseFloat(strings.TrimSpace(st.ValueText), 64); err == nil && v > 0 {
			s.mu.Lock()
			s.redTeaPriceCNY = v
			s.mu.Unlock()
		}
	}

	existing, err := s.store.ListExchangeRates(ctx)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	s.mu.Lock()
	for _, r := range existing {
		code := strings.ToUpper(r.Currency)
		r.Currency = code
		s.rates[code] = r
		have[code] = true
	}
	s.mu.Unlock()

	for code, def := range DefaultRatesToUSD {
		if !have[code] {
			val := def
			if code == "RTB" {
				val = math.Round((s.EffectiveRateToUSD("CNY")/s.RedTeaPriceCNY())*10000) / 10000
				s.mu.Lock()
				cur := s.rates["RTB"]
				cur.Currency = "RTB"
				cur.RateToUSD = val
				s.rates["RTB"] = cur
				s.mu.Unlock()
			}
			if err := s.store.UpsertExchangeRate(ctx, code, val); err != nil {
				return err
			}
		}
	}
	return nil
}

// RedTeaPriceCNY returns the configured unit price (CNY per bottle) of RTB.
func (s *Service) RedTeaPriceCNY() float64 {
	s.mu.RLock()
	p := s.redTeaPriceCNY
	s.mu.RUnlock()
	if p <= 0 {
		return defaultRedTeaPriceCNY
	}
	return p
}

// SetRedTeaPriceCNY persists the RTB unit price in CNY and recomputes RTB's auto rate (preserving any manual override).
func (s *Service) SetRedTeaPriceCNY(ctx context.Context, price float64) error {
	if price <= 0 {
		return fmt.Errorf("black tea unit price must be > 0")
	}
	if err := s.store.SetSetting(ctx, "redtea_unit_price_cny", fmt.Sprintf("%.2f", price), false); err != nil {
		return err
	}
	s.mu.Lock()
	s.redTeaPriceCNY = price
	s.mu.Unlock()

	rtbRate := math.Round((s.EffectiveRateToUSD("CNY")/price)*10000) / 10000
	if err := s.store.UpsertExchangeRate(ctx, "RTB", rtbRate); err != nil {
		return err
	}
	s.mu.Lock()
	cur := s.rates["RTB"]
	cur.Currency = "RTB"
	cur.RateToUSD = rtbRate
	cur.UpdatedAt = db.NowRFC3339()
	s.rates["RTB"] = cur
	s.mu.Unlock()
	return nil
}

// SetEndpoints allows overriding FX API URLs (useful for tests).
func (s *Service) SetEndpoints(primary, backup string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.primaryURL = primary
	s.backupURL = backup
}

// SyncRates fetches live USD-relative exchange rates and persists them (preserving overrides).
func (s *Service) SyncRates(ctx context.Context) error {
	s.mu.RLock()
	pURL, bURL := s.primaryURL, s.backupURL
	s.mu.RUnlock()

	rates, err := s.fetchOpenER(ctx, pURL)
	if err != nil {
		rates, err = s.fetchFrankfurter(ctx, bURL)
		if err != nil {
			return fmt.Errorf("sync fx rates failed: %w", err)
		}
	}
	rates["USD"] = 1.0
	cnyRate := rates["CNY"]
	if cnyRate <= 0 {
		cnyRate = s.EffectiveRateToUSD("CNY")
	}
	rates["RTB"] = math.Round((cnyRate/s.RedTeaPriceCNY())*10000) / 10000

	targets := make(map[string]struct{}, len(DefaultRatesToUSD)+len(s.rates))
	for code := range DefaultRatesToUSD {
		targets[code] = struct{}{}
	}
	s.mu.RLock()
	for code := range s.rates {
		targets[strings.ToUpper(strings.TrimSpace(code))] = struct{}{}
	}
	s.mu.RUnlock()

	now := db.NowRFC3339()
	for code := range targets {
		val, ok := rates[code]
		if !ok || val <= 0 {
			continue
		}
		if err := s.store.UpsertExchangeRate(ctx, code, val); err != nil {
			return err
		}
		s.mu.Lock()
		cur := s.rates[code]
		cur.Currency = code
		cur.RateToUSD = val
		cur.UpdatedAt = now
		s.rates[code] = cur
		s.mu.Unlock()
	}
	return nil
}

func (s *Service) fetchOpenER(ctx context.Context, url string) (map[string]float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("open.er-api status %d", resp.StatusCode)
	}
	var payload struct {
		Result string             `json:"result"`
		Rates  map[string]float64 `json:"rates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if len(payload.Rates) == 0 {
		return nil, fmt.Errorf("empty rates payload")
	}
	return payload.Rates, nil
}

func (s *Service) fetchFrankfurter(ctx context.Context, url string) (map[string]float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("frankfurter status %d", resp.StatusCode)
	}
	var payload struct {
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if len(payload.Rates) == 0 {
		return nil, fmt.Errorf("empty frankfurter payload")
	}
	return payload.Rates, nil
}

// EffectiveRateToUSD returns the active rate (manual override when enabled, else synced rate).
func (s *Service) EffectiveRateToUSD(code string) float64 {
	c := strings.ToUpper(strings.TrimSpace(code))
	if c == "" || c == "USD" {
		return 1.0
	}
	s.mu.RLock()
	r, ok := s.rates[c]
	s.mu.RUnlock()
	if ok {
		if r.IsOverride && r.ManualOverride != nil && *r.ManualOverride > 0 {
			return *r.ManualOverride
		}
		if r.RateToUSD > 0 {
			return r.RateToUSD
		}
	}
	if def, ok := DefaultRatesToUSD[c]; ok {
		return def
	}
	return 1.0
}

// Convert converts amount from currency `from` into currency `to`.
func (s *Service) Convert(amount float64, from, to string) float64 {
	f := strings.ToUpper(strings.TrimSpace(from))
	t := strings.ToUpper(strings.TrimSpace(to))
	if f == t || amount == 0 {
		return amount
	}
	fromRate := s.EffectiveRateToUSD(f)
	toRate := s.EffectiveRateToUSD(t)
	if fromRate <= 0 {
		return amount
	}
	usd := amount / fromRate
	return usd * toRate
}

// SetOverride sets or clears a manual FX rate override relative to USD.
func (s *Service) SetOverride(ctx context.Context, currency string, rateToUSD *float64) error {
	code := strings.ToUpper(strings.TrimSpace(currency))
	if code == "" {
		return fmt.Errorf("currency code required")
	}
	if rateToUSD != nil && *rateToUSD <= 0 {
		return fmt.Errorf("override rate must be > 0")
	}
	if err := s.store.SetExchangeRateOverride(ctx, code, rateToUSD); err != nil {
		return err
	}
	s.mu.Lock()
	cur := s.rates[code]
	cur.Currency = code
	if rateToUSD == nil {
		cur.IsOverride = false
		cur.ManualOverride = nil
		if def, ok := DefaultRatesToUSD[code]; ok && cur.RateToUSD <= 0 {
			cur.RateToUSD = def
		}
	} else {
		v := *rateToUSD
		cur.IsOverride = true
		cur.ManualOverride = &v
	}
	cur.UpdatedAt = db.NowRFC3339()
	s.rates[code] = cur
	s.mu.Unlock()
	return nil
}

// List returns current rates sorted cleanly from DB.
func (s *Service) List(ctx context.Context) ([]db.ExchangeRate, error) {
	return s.store.ListExchangeRates(ctx)
}
