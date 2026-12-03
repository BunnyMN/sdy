package events

// Ticket payments go through Wire (https://docs.wire.mn/docs), which fronts
// QPay: a PaymentIntent is created and confirmed with the "qpay" operator, and
// QPay's own QR and bank-app links come back in next_action. Paid means the
// intent's status is "succeeded" — asked of Wire every time, never taken from
// a webhook or the client.
//
// The shape follows the integration that already runs in production for Basu
// (src/platform/ledger/wire.ts): a sk_test_ key pays with Wire's "sandbox"
// operator and moves no money; a live key pays with "qpay". Every POST carries
// an Idempotency-Key, so a retried request never makes a second invoice.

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
	"time"
)

const defaultWireBase = "https://api.wire.mn/v1"

type wireConfig struct {
	BaseURL   string
	SecretKey string
}

func wireConfigFromEnv() wireConfig {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("WIRE_API_BASE")), "/")
	if base == "" {
		base = defaultWireBase
	}
	return wireConfig{BaseURL: base, SecretKey: strings.TrimSpace(os.Getenv("WIRE_SECRET_KEY"))}
}

func (c wireConfig) enabled() bool { return c.SecretKey != "" }

// operator is who carries the money: Wire's sandbox for a test key, QPay live.
func (c wireConfig) operator() string {
	if strings.HasPrefix(c.SecretKey, "sk_test_") {
		return "sandbox"
	}
	return "qpay"
}

type wireClient struct {
	cfg  wireConfig
	http *http.Client
}

func newWire(cfg wireConfig) *wireClient {
	return &wireClient{cfg: cfg, http: &http.Client{Timeout: 15 * time.Second}}
}

var errPaymentsDisabled = errors.New("online payment is not configured (WIRE_SECRET_KEY)")

// wireError is Wire's answer to a refused call.
type wireError struct {
	Status    int
	Code      string
	Message   string
	RequestID string
}

func (e *wireError) Error() string {
	return fmt.Sprintf("wire answered %d %s: %s (request %s)", e.Status, e.Code, e.Message, e.RequestID)
}

func (w *wireClient) call(ctx context.Context, method, path, idempotencyKey string, body any, out any) error {
	if w == nil || !w.cfg.enabled() {
		return errPaymentsDisabled
	}
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	// A retry that meets the first one still running is told to wait, not
	// given a second invoice: that is what the key is for.
	for attempt := 0; ; attempt++ {
		var reader io.Reader
		if raw != nil {
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, w.cfg.BaseURL+path, reader)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+w.cfg.SecretKey)
		req.Header.Set("Accept", "application/json")
		if raw != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if idempotencyKey != "" {
			req.Header.Set("Idempotency-Key", idempotencyKey)
		}
		resp, err := w.http.Do(req)
		if err != nil {
			return err
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		_ = resp.Body.Close()
		if resp.StatusCode/100 == 2 {
			if out == nil {
				return nil
			}
			return json.Unmarshal(data, out)
		}
		var answer struct {
			Error struct {
				Code      string `json:"code"`
				Message   string `json:"message"`
				RequestID string `json:"request_id"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &answer)
		if resp.StatusCode == http.StatusConflict && answer.Error.Code == "idempotency_in_flight" && attempt < 3 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(1500 * time.Millisecond):
			}
			continue
		}
		return &wireError{Status: resp.StatusCode, Code: answer.Error.Code, Message: answer.Error.Message, RequestID: answer.Error.RequestID}
	}
}

// QPayLink is a bank app's deep link for the QR.
type QPayLink struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Logo        string `json:"logo"`
	Link        string `json:"link"`
}

type wireIntent struct {
	ID         string  `json:"id"`
	Status     string  `json:"status"`
	Amount     float64 `json:"amount"`
	ExpiresAt  int64   `json:"expires_at"`
	NextAction *struct {
		Type string `json:"type"`
		QR   *struct {
			Text      string     `json:"text"`
			ImageURL  string     `json:"image_url"`
			Deeplinks []QPayLink `json:"deeplinks"`
		} `json:"qr"`
	} `json:"next_action"`
}

// ticketInvoice is what the member is shown to pay.
type ticketInvoice struct {
	IntentID string
	QRText   string
	Links    []QPayLink
}

// createInvoice makes a QPay invoice through Wire: an intent for amount, then
// confirmed with the operator so QPay's QR comes back. ref makes both calls
// idempotent; metadata ties the intent back to the payment row.
func (w *wireClient) createInvoice(ctx context.Context, ref, description string, amount int, metadata map[string]string) (ticketInvoice, error) {
	var intent wireIntent
	if err := w.call(ctx, http.MethodPost, "/payment_intents", "pi-"+ref, map[string]any{
		"amount":            amount,
		"currency":          "MNT",
		"description":       description,
		"allowed_operators": []string{w.cfg.operator()},
		"metadata":          metadata,
	}, &intent); err != nil {
		return ticketInvoice{}, err
	}
	if intent.ID == "" {
		return ticketInvoice{}, errors.New("wire: the payment intent came back without an id")
	}
	var confirmed wireIntent
	if err := w.call(ctx, http.MethodPost, "/payment_intents/"+url.PathEscape(intent.ID)+"/confirm", "confirm-"+ref,
		map[string]any{"operator": w.cfg.operator()}, &confirmed); err != nil {
		// The intent is there but has no QR: let it go rather than leave it open.
		_ = w.cancel(context.WithoutCancel(ctx), intent.ID)
		return ticketInvoice{}, err
	}
	if confirmed.NextAction == nil || confirmed.NextAction.QR == nil || confirmed.NextAction.QR.Text == "" {
		_ = w.cancel(context.WithoutCancel(ctx), intent.ID)
		return ticketInvoice{}, errors.New("wire confirmed the invoice without a QR")
	}
	links := confirmed.NextAction.QR.Deeplinks
	if links == nil {
		links = []QPayLink{}
	}
	return ticketInvoice{IntentID: intent.ID, QRText: confirmed.NextAction.QR.Text, Links: links}, nil
}

// intentState is what Wire says of an invoice now.
type intentState struct {
	Paid   bool // succeeded, for at least the amount asked
	Closed bool // canceled or expired unpaid: it can no longer be paid
	Status string
}

func (w *wireClient) state(ctx context.Context, intentID string, amount int) (intentState, error) {
	var intent wireIntent
	if err := w.call(ctx, http.MethodGet, "/payment_intents/"+url.PathEscape(intentID), "", nil, &intent); err != nil {
		return intentState{}, err
	}
	return intentState{
		Paid:   intent.Status == "succeeded" && intent.Amount+0.001 >= float64(amount),
		Closed: intent.Status == "canceled",
		Status: intent.Status,
	}, nil
}

// cancel lets an unpaid invoice go; Wire refuses for one already paid.
func (w *wireClient) cancel(ctx context.Context, intentID string) error {
	return w.call(ctx, http.MethodPost, "/payment_intents/"+url.PathEscape(intentID)+"/cancel", "cancel-"+intentID, map[string]any{}, nil)
}
