package events

// QPay merchant API v2 (https://developer.qpay.mn/mn/docs/merchant?version=2.0.0).
//
// Only what tickets need: a token, an invoice, a payment check. The request
// bodies are the documented ones; the response is read leniently, because the
// documentation shows requests but not every response field. Payment is never
// taken from a callback: it is what POST /v2/payment/check answers.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type qpayConfig struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
	InvoiceCode  string
	// PublicOrigin is where QPay's callback points. Nothing trusts the
	// callback; the field is required by the invoice API.
	PublicOrigin string
}

func qpayConfigFromEnv() qpayConfig {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("QPAY_BASE_URL")), "/")
	if base == "" {
		base = "https://merchant.qpay.mn"
	}
	return qpayConfig{
		BaseURL:      base,
		ClientID:     strings.TrimSpace(os.Getenv("QPAY_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(os.Getenv("QPAY_CLIENT_SECRET")),
		InvoiceCode:  strings.TrimSpace(os.Getenv("QPAY_INVOICE_CODE")),
		PublicOrigin: strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_ORIGIN")), "/"),
	}
}

func (c qpayConfig) enabled() bool {
	return c.ClientID != "" && c.ClientSecret != "" && c.InvoiceCode != ""
}

type qpayClient struct {
	cfg  qpayConfig
	http *http.Client

	mu      sync.Mutex
	token   string
	expires time.Time
}

func newQPay(cfg qpayConfig) *qpayClient {
	return &qpayClient{cfg: cfg, http: &http.Client{Timeout: 20 * time.Second}}
}

var errQPayDisabled = errors.New("qpay is not configured (QPAY_CLIENT_ID / QPAY_CLIENT_SECRET / QPAY_INVOICE_CODE)")

func (q *qpayClient) accessToken(ctx context.Context) (string, error) {
	if q == nil || !q.cfg.enabled() {
		return "", errQPayDisabled
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.token != "" && time.Now().Before(q.expires) {
		return q.token, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.cfg.BaseURL+"/v2/auth/token", nil)
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(q.cfg.ClientID, q.cfg.ClientSecret)
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := q.do(req, &out); err != nil {
		return "", fmt.Errorf("qpay token: %w", err)
	}
	if out.AccessToken == "" {
		return "", errors.New("qpay token: no access_token in the answer")
	}
	// The docs call expires_in an absolute Unix time; a small number would be
	// seconds from now. Either way renew a minute early, and never trust a
	// token for longer than an hour.
	expires := time.Now().Add(time.Hour)
	switch {
	case out.ExpiresIn > 1_000_000_000:
		if at := time.Unix(out.ExpiresIn, 0); at.Before(expires) {
			expires = at
		}
	case out.ExpiresIn > 0:
		if at := time.Now().Add(time.Duration(out.ExpiresIn) * time.Second); at.Before(expires) {
			expires = at
		}
	}
	q.token, q.expires = out.AccessToken, expires.Add(-time.Minute)
	return q.token, nil
}

func (q *qpayClient) do(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	resp, err := q.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("qpay answered %d: %s", resp.StatusCode, strings.TrimSpace(string(body[:min(len(body), 300)])))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

func (q *qpayClient) authorised(ctx context.Context, method, path string, payload any, out any) error {
	token, err := q.accessToken(ctx)
	if err != nil {
		return err
	}
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, q.cfg.BaseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	err = q.do(req, out)
	if err != nil && strings.Contains(err.Error(), "answered 401") {
		// A token QPay no longer accepts: forget it so the next call signs in.
		q.mu.Lock()
		q.token = ""
		q.mu.Unlock()
	}
	return err
}

// QPayLink is a bank app's deep link from the invoice answer.
type QPayLink struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Logo        string `json:"logo"`
	Link        string `json:"link"`
}

type qpayInvoice struct {
	InvoiceID string     `json:"invoice_id"`
	QRText    string     `json:"qr_text"`
	ShortURL  string     `json:"qPay_shortUrl"`
	URLs      []QPayLink `json:"urls"`
}

func (q *qpayClient) createInvoice(ctx context.Context, senderNo, receiver, description string, amount int, callback string) (qpayInvoice, error) {
	var out qpayInvoice
	err := q.authorised(ctx, http.MethodPost, "/v2/invoice", map[string]any{
		"invoice_code":          q.cfg.InvoiceCode,
		"sender_invoice_no":     senderNo,
		"invoice_receiver_code": receiver,
		"invoice_description":   description,
		"amount":                amount,
		"callback_url":          callback,
	}, &out)
	if err == nil && out.InvoiceID == "" {
		err = errors.New("qpay invoice: no invoice_id in the answer")
	}
	return out, err
}

type qpayCheck struct {
	// Numbers arrive as JSON numbers or as strings ("50000.00"); both read.
	Count      json.RawMessage `json:"count"`
	PaidAmount json.RawMessage `json:"paid_amount"`
	Rows       []struct {
		PaymentID     json.RawMessage `json:"payment_id"`
		PaymentStatus string          `json:"payment_status"`
		PaymentAmount json.RawMessage `json:"payment_amount"`
	} `json:"rows"`
}

// number reads a JSON number or a quoted number; anything else is 0.
func number(raw json.RawMessage) float64 {
	var v float64
	if _, err := fmt.Sscan(strings.Trim(strings.TrimSpace(string(raw)), `"`), &v); err != nil {
		return 0
	}
	return v
}

// paid reports whether QPay records at least amount paid against the invoice,
// and one of its payment ids. It needs a PAID row with an id: a bare
// paid_amount without one is not taken as payment.
func (c qpayCheck) paid(amount int) (bool, string) {
	id := ""
	sum := 0.0
	for _, row := range c.Rows {
		if !strings.EqualFold(row.PaymentStatus, "PAID") {
			continue
		}
		if id == "" {
			id = strings.Trim(strings.TrimSpace(string(row.PaymentID)), `"`)
		}
		sum += number(row.PaymentAmount)
	}
	total := number(c.PaidAmount)
	if sum > total {
		total = sum
	}
	return id != "" && id != "null" && total+0.001 >= float64(amount), id
}

// cancelInvoice withdraws an unpaid invoice so it can no longer be paid.
func (q *qpayClient) cancelInvoice(ctx context.Context, invoiceID string) error {
	return q.authorised(ctx, http.MethodDelete, "/v2/invoice/"+url.PathEscape(invoiceID), nil, nil)
}

func (q *qpayClient) checkInvoice(ctx context.Context, invoiceID string) (qpayCheck, error) {
	var out qpayCheck
	err := q.authorised(ctx, http.MethodPost, "/v2/payment/check", map[string]any{
		"object_type": "INVOICE",
		"object_id":   invoiceID,
		"offset":      map[string]int{"page_number": 1, "page_limit": 100},
	}, &out)
	return out, err
}
