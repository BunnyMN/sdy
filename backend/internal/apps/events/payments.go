package events

// Tickets (1.9.0): an event with a ticket_price confirms a registration once
// its ticket is paid. The member asks for a QPay invoice, pays it in their bank
// app, and the app asks the server to check; the server asks QPay. A paid
// registration shows as "Төлсөн" on the member's screen and the organiser's
// list. The organiser may also record a payment taken another way (cash at the
// door), with the reason in the audit log.
//
// events_payments is written only here, on the platform path (outside the
// row-level policies): the row belongs to the organising branch while the
// payer may be a guest from another, and no tenant session may write a payment
// — the tenant role has SELECT on it and nothing else (migration 00012).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// pendingInvoiceReuse is how long an unpaid invoice is handed back instead of
// a new one, so a member who opens the screen twice pays one invoice.
const pendingInvoiceReuse = 30 * time.Minute

type Payment struct {
	ID        string     `json:"id"`
	Amount    int        `json:"amount"`
	Status    string     `json:"status"`
	QRText    string     `json:"qr_text"`
	ShortURL  string     `json:"short_url"`
	URLs      []QPayLink `json:"urls"`
	CreatedAt time.Time  `json:"created_at"`
	PaidAt    *time.Time `json:"paid_at"`
}

// platform is ctx on the platform path for the payment rows: no tenant, so
// every query below names the event and the person itself.
func platform(ctx context.Context) context.Context { return nexus.WithoutWorkspace(ctx) }

// ticketEvent is the event as the caller sees it, own branch or shared.
func (m *Module) ticketEvent(ctx context.Context, claims nexus.UserClaims, id string) (Event, error) {
	e, err := m.loadEvent(ctx, claims.WorkspaceID, claims.UserID, id)
	if noRows(err) {
		e, err = m.loadSharedEvent(ctx, claims.WorkspaceID, claims.UserID, id)
	}
	return e, err
}

// pay is POST /api/v1/events/{id}/pay: a QPay invoice for the caller's ticket.
func (m *Module) pay(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	e, err := m.ticketEvent(r.Context(), claims, id)
	if err != nil {
		eventError(w, err)
		return
	}
	switch {
	case e.TicketPrice <= 0:
		nexus.Error(w, http.StatusConflict, "this event has no ticket to pay")
		return
	case e.MyPaid:
		nexus.Error(w, http.StatusConflict, "your ticket is already paid")
		return
	case e.MyStatus != "registered" && e.MyStatus != "attended":
		nexus.Error(w, http.StatusConflict, "register for the event before paying")
		return
	case e.Status == "cancelled":
		nexus.Error(w, http.StatusConflict, ErrEventCancelled)
		return
	}
	ctx := platform(r.Context())
	if existing, err := m.pendingPayment(ctx, e.BranchID, id, claims.UserID, e.TicketPrice); err == nil {
		nexus.JSON(w, http.StatusOK, existing)
		return
	} else if !noRows(err) {
		nexus.Error(w, http.StatusInternalServerError, "could not prepare the payment")
		return
	}
	if !m.qpay.cfg.enabled() {
		nexus.Error(w, http.StatusServiceUnavailable, "online payment is not available; pay the organiser")
		return
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not prepare the payment")
		return
	}
	senderNo := hex.EncodeToString(raw)
	title := []rune(e.Title)
	if len(title) > 120 {
		title = title[:120]
	}
	callback := m.qpay.cfg.PublicOrigin + "/member"
	invoice, err := m.qpay.createInvoice(r.Context(), senderNo, claims.UserID[:8], string(title)+" — тасалбар", e.TicketPrice, callback)
	if err != nil {
		slog.Warn("events: qpay invoice failed", "event_id", id, "error", err)
		nexus.Error(w, http.StatusBadGateway, "QPay could not create the invoice; try again")
		return
	}
	urls, _ := json.Marshal(invoice.URLs)
	var p Payment
	err = m.db.QueryRow(ctx, `INSERT INTO events_payments (tenant_id,event_id,user_id,amount,invoice_id,qr_text,short_url,urls)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		RETURNING id::text, amount, status, qr_text, short_url, urls, created_at, paid_at`,
		e.BranchID, id, claims.UserID, e.TicketPrice, invoice.InvoiceID, invoice.QRText, invoice.ShortURL, urls).
		Scan(&p.ID, &p.Amount, &p.Status, &p.QRText, &p.ShortURL, &p.URLs, &p.CreatedAt, &p.PaidAt)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record the invoice")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.ticket.invoice", id,
		map[string]any{"payment_id": p.ID, "amount": p.Amount, "branch_id": e.BranchID})
	nexus.JSON(w, http.StatusOK, p)
}

func (m *Module) pendingPayment(ctx context.Context, tenantID, eventID, userID string, amount int) (Payment, error) {
	var p Payment
	err := m.db.QueryRow(ctx, `SELECT id::text, amount, status, qr_text, short_url, urls, created_at, paid_at
		FROM events_payments
		WHERE tenant_id=$1 AND event_id=$2 AND user_id=$3 AND status='pending' AND amount=$4 AND created_at > $5
		ORDER BY created_at DESC LIMIT 1`, tenantID, eventID, userID, amount, time.Now().Add(-pendingInvoiceReuse)).
		Scan(&p.ID, &p.Amount, &p.Status, &p.QRText, &p.ShortURL, &p.URLs, &p.CreatedAt, &p.PaidAt)
	return p, err
}

// checkPayment is POST /api/v1/events/{id}/pay/check: asks QPay about the
// caller's open invoices for this event and settles the one that is paid.
func (m *Module) checkPayment(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	e, err := m.ticketEvent(r.Context(), claims, id)
	if err != nil {
		eventError(w, err)
		return
	}
	if e.MyPaid {
		nexus.JSON(w, http.StatusOK, map[string]any{"paid": true})
		return
	}
	ctx := platform(r.Context())
	rows, err := m.db.Query(ctx, `SELECT id::text, invoice_id, amount FROM events_payments
		WHERE tenant_id=$1 AND event_id=$2 AND user_id=$3 AND status='pending' AND provider='qpay'
		ORDER BY created_at DESC LIMIT 5`, e.BranchID, id, claims.UserID)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not check the payment")
		return
	}
	type open struct {
		id, invoice string
		amount      int
	}
	var invoices []open
	for rows.Next() {
		var o open
		if err := rows.Scan(&o.id, &o.invoice, &o.amount); err != nil {
			rows.Close()
			nexus.Error(w, http.StatusInternalServerError, "could not check the payment")
			return
		}
		invoices = append(invoices, o)
	}
	rows.Close()
	for _, o := range invoices {
		check, err := m.qpay.checkInvoice(r.Context(), o.invoice)
		if err != nil {
			slog.Warn("events: qpay check failed", "payment_id", o.id, "error", err)
			nexus.Error(w, http.StatusBadGateway, "QPay could not be reached; try again")
			return
		}
		paid, providerID := check.paid(o.amount)
		if !paid {
			continue
		}
		if err := m.settle(ctx, o.id, providerID); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not record the payment")
			return
		}
		nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.ticket.paid", id,
			map[string]any{"payment_id": o.id, "provider_payment_id": providerID, "branch_id": e.BranchID})
		nexus.JSON(w, http.StatusOK, map[string]any{"paid": true})
		return
	}
	nexus.JSON(w, http.StatusOK, map[string]any{"paid": false})
}

// settle marks a payment paid and its registration paid, once.
func (m *Module) settle(ctx context.Context, paymentID, providerID string) error {
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var tenant, event, user string
	err = tx.QueryRow(ctx, `UPDATE events_payments SET status='paid', paid_at=now(), provider_payment_id=$2
		WHERE id=$1 AND status='pending' RETURNING tenant_id::text, event_id::text, user_id::text`,
		paymentID, providerID).Scan(&tenant, &event, &user)
	if noRows(err) {
		return nil // settled by a concurrent check
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE events_attendance SET paid_at=COALESCE(paid_at, now())
		WHERE tenant_id=$1 AND event_id=$2 AND user_id=$3`, tenant, event, user); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// markPaid is PUT /api/v1/events/{id}/attendance/{userID}/paid (events.manage),
// body {paid, note}: the organiser records a ticket paid another way, or takes
// that record back. A reason is required either way.
func (m *Module) markPaid(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id, userID := chi.URLParam(r, "id"), chi.URLParam(r, "userID")
	var in struct {
		Paid bool   `json:"paid"`
		Note string `json:"note"`
	}
	if err := decode(r, &in); err != nil {
		nexus.Error(w, http.StatusBadRequest, "the request could not be read")
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if in.Note == "" || len([]rune(in.Note)) > 500 {
		nexus.Error(w, http.StatusBadRequest, "provide a reason (at most 500 characters)")
		return
	}
	if userID == claims.UserID {
		nexus.Error(w, http.StatusForbidden, "you cannot record your own payment")
		return
	}
	tx, e, err := m.lockEvent(r.Context(), claims.WorkspaceID, userID, id)
	if err != nil {
		eventError(w, err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	if e.MyStatus == "" {
		nexus.Error(w, http.StatusNotFound, "that person is not on this event's list")
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE events_attendance
		SET paid_at = CASE WHEN $4 THEN COALESCE(paid_at, now()) ELSE NULL END
		WHERE tenant_id=$1 AND event_id=$2 AND user_id=$3`, claims.WorkspaceID, id, userID, in.Paid); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record the payment")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record the payment")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.ticket.mark", id,
		map[string]any{"user_id": userID, "paid": in.Paid, "reason": in.Note})
	nexus.JSON(w, http.StatusOK, map[string]any{"paid": in.Paid})
}
