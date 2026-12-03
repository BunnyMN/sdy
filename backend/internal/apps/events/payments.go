package events

// Tickets (1.9.0): an event with a ticket_price confirms a registration once
// its ticket is paid. The member asks for a QPay invoice (made through Wire,
// wire.go), pays it in their bank app, and the app asks the server to check;
// the server asks Wire. A paid
// registration shows as paid on the member's screen and the organiser's list.
// The organiser may also record a payment taken another way (cash at the
// door), with the reason in the audit log.
//
// Money taken is never lost from the record:
//   - an invoice is only marked cancelled once Wire cancelled it (or let it
//     expire unpaid), so
//     every invoice that could still be paid stays pending and is checked;
//   - a payment that arrives for a registration that is gone (withdrawn) or
//     already paid is still recorded as paid, with refund_note set, and shows
//     in the organiser's payment list for a refund;
//   - before a new invoice is issued the open ones are checked and, if unpaid,
//     cancelled at Wire; one person's invoices are issued under a lock.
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
	"errors"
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

const (
	refundNoRegistration = "бүртгэлгүй төлбөр — буцаан олгох"
	refundDuplicate      = "давхар төлбөр — буцаан олгох"
)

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

func (m *Module) paymentsEnabled() bool { return m.wire != nil && m.wire.cfg.enabled() }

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

type openInvoice struct {
	id, invoice string
	amount      int
	created     time.Time
}

func (m *Module) openInvoices(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, tenantID, eventID, userID string) ([]openInvoice, error) {
	rows, err := q.Query(ctx, `SELECT id::text, invoice_id, amount, created_at FROM events_payments
		WHERE tenant_id=$1 AND event_id=$2 AND ($3 = '' OR user_id::text=$3) AND status='pending' AND provider='wire'
		ORDER BY created_at DESC LIMIT 50`, tenantID, eventID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []openInvoice
	for rows.Next() {
		var o openInvoice
		if err := rows.Scan(&o.id, &o.invoice, &o.amount, &o.created); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// settleOpen asks Wire about each open invoice, records the paid ones and
// closes those Wire let go unpaid. It reports how many it settled.
func (m *Module) settleOpen(ctx context.Context, invoices []openInvoice) (int, error) {
	settled := 0
	for _, o := range invoices {
		state, err := m.wire.state(ctx, o.invoice, o.amount)
		if err != nil {
			return settled, err
		}
		switch {
		case state.Paid:
			if err := m.settle(platform(ctx), o.id, o.invoice); err != nil {
				return settled, err
			}
			settled++
		case state.Closed:
			// Canceled or expired at Wire: it can no longer be paid.
			if _, err := m.db.Exec(platform(ctx), `UPDATE events_payments SET status='cancelled' WHERE id=$1 AND status='pending'`, o.id); err != nil {
				return settled, err
			}
		}
	}
	return settled, nil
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
	if !m.paymentsEnabled() {
		nexus.Error(w, http.StatusServiceUnavailable, "online payment is not available; pay the organiser")
		return
	}
	ctx := platform(r.Context())
	// One person's invoices for one event are issued one at a time.
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not prepare the payment")
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('events.pay:' || $1 || ':' || $2, 0))`, id, claims.UserID); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not prepare the payment")
		return
	}
	open, err := m.openInvoices(ctx, tx, e.BranchID, id, claims.UserID)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not prepare the payment")
		return
	}
	// An invoice paid since the last check settles the ticket: no new one.
	settled, err := m.settleOpen(r.Context(), open)
	if err != nil {
		slog.Warn("events: wire check before invoice failed", "event_id", id, "error", err)
		nexus.Error(w, http.StatusBadGateway, "QPay could not be reached; try again")
		return
	}
	if settled > 0 {
		nexus.Error(w, http.StatusConflict, "your ticket is already paid")
		return
	}
	for _, o := range open {
		if o.amount == e.TicketPrice && time.Since(o.created) < pendingInvoiceReuse {
			p, err := m.paymentByID(ctx, tx, o.id)
			if err != nil {
				nexus.Error(w, http.StatusInternalServerError, "could not prepare the payment")
				return
			}
			nexus.JSON(w, http.StatusOK, p)
			return
		}
	}
	// The older ones are withdrawn at QPay before a new one is issued; one
	// QPay would not cancel stays pending and is still checked.
	for _, o := range open {
		if err := m.wire.cancel(r.Context(), o.invoice); err != nil {
			slog.Warn("events: wire cancel failed; the invoice stays open", "payment_id", o.id, "error", err)
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE events_payments SET status='cancelled' WHERE id=$1 AND status='pending'`, o.id); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not prepare the payment")
			return
		}
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not prepare the payment")
		return
	}
	ref := hex.EncodeToString(raw)
	title := []rune(e.Title)
	if len(title) > 120 {
		title = title[:120]
	}
	invoice, err := m.wire.createInvoice(r.Context(), ref, string(title)+" — тасалбар", e.TicketPrice,
		map[string]string{"event_id": id, "user_id": claims.UserID, "ref": ref, "app": "mn.sdy.events"})
	if err != nil {
		slog.Warn("events: wire invoice failed", "event_id", id, "error", err)
		nexus.Error(w, http.StatusBadGateway, "QPay could not create the invoice; try again")
		return
	}
	if len(invoice.QRText) > 2000 {
		slog.Warn("events: wire QR text longer than the column", "event_id", id, "length", len(invoice.QRText))
		_ = m.wire.cancel(r.Context(), invoice.IntentID)
		nexus.Error(w, http.StatusBadGateway, "QPay could not create the invoice; try again")
		return
	}
	urls, _ := json.Marshal(invoice.Links)
	var paymentID string
	if err := tx.QueryRow(ctx, `INSERT INTO events_payments (tenant_id,event_id,user_id,amount,provider,invoice_id,qr_text,urls)
		VALUES ($1,$2,$3,$4,'wire',$5,$6,$7) RETURNING id::text`,
		e.BranchID, id, claims.UserID, e.TicketPrice, invoice.IntentID, invoice.QRText, urls).Scan(&paymentID); err != nil {
		// Wire made an invoice nobody will find: let it go.
		_ = m.wire.cancel(r.Context(), invoice.IntentID)
		nexus.Error(w, http.StatusInternalServerError, "could not record the invoice")
		return
	}
	p, err := m.paymentByID(ctx, tx, paymentID)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record the invoice")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record the invoice")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.ticket.invoice", id,
		map[string]any{"payment_id": p.ID, "amount": p.Amount, "branch_id": e.BranchID})
	nexus.JSON(w, http.StatusOK, p)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return ""
}

func (m *Module) paymentByID(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, paymentID string) (Payment, error) {
	var p Payment
	err := q.QueryRow(ctx, `SELECT id::text, amount, status, qr_text, short_url, urls, created_at, paid_at
		FROM events_payments WHERE id=$1`, paymentID).
		Scan(&p.ID, &p.Amount, &p.Status, &p.QRText, &p.ShortURL, &p.URLs, &p.CreatedAt, &p.PaidAt)
	if p.URLs == nil {
		p.URLs = []QPayLink{}
	}
	return p, err
}

// checkPayment is POST /api/v1/events/{id}/pay/check: asks QPay about every
// open invoice of the caller's for this event and records those paid.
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
	open, err := m.openInvoices(platform(r.Context()), m.db, e.BranchID, id, claims.UserID)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not check the payment")
		return
	}
	settled, err := m.settleOpen(r.Context(), open)
	if err != nil {
		slog.Warn("events: wire check failed", "event_id", id, "error", err)
		if !e.MyPaid {
			nexus.Error(w, http.StatusBadGateway, "QPay could not be reached; try again")
			return
		}
	}
	if settled > 0 {
		nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.ticket.paid", id,
			map[string]any{"settled": settled, "branch_id": e.BranchID})
		if e, err = m.ticketEvent(r.Context(), claims, id); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not check the payment")
			return
		}
	}
	nexus.JSON(w, http.StatusOK, map[string]any{"paid": e.MyPaid})
}

// settle records a payment QPay confirmed, once. The registration is locked
// and marked paid; if there is none, or it was paid already, the money is
// still recorded, with a note for the organiser to refund it.
func (m *Module) settle(ctx context.Context, paymentID, providerID string) error {
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var tenant, event, user string
	err = tx.QueryRow(ctx, `SELECT tenant_id::text, event_id::text, user_id::text FROM events_payments
		WHERE id=$1 AND status='pending' FOR UPDATE`, paymentID).Scan(&tenant, &event, &user)
	if noRows(err) {
		return nil // settled by a concurrent check
	}
	if err != nil {
		return err
	}
	// The same lock every attendance change takes, so a withdrawal cannot
	// slip between this check and the update.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM events_events WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, event, tenant); err != nil {
		return err
	}
	var paidAt *time.Time
	note := ""
	err = tx.QueryRow(ctx, `SELECT paid_at FROM events_attendance WHERE tenant_id=$1 AND event_id=$2 AND user_id=$3 FOR UPDATE`,
		tenant, event, user).Scan(&paidAt)
	switch {
	case noRows(err):
		note = refundNoRegistration
	case err != nil:
		return err
	case paidAt != nil:
		note = refundDuplicate
	default:
		if _, err := tx.Exec(ctx, `UPDATE events_attendance SET paid_at=now() WHERE tenant_id=$1 AND event_id=$2 AND user_id=$3`,
			tenant, event, user); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE events_payments SET status='paid', paid_at=now(), provider_payment_id=$2, refund_note=$3 WHERE id=$1`,
		paymentID, truncate(providerID, 128), note); err != nil {
		return err
	}
	if note != "" {
		slog.Warn("events: a ticket payment needs a refund", "payment_id", paymentID, "event_id", event, "user_id", user, "reason", note)
	}
	return tx.Commit(ctx)
}

// cancelOpenInvoices withdraws a person's unpaid invoices for an event at
// QPay, after their registration is gone. One QPay would not cancel stays
// pending, so that a payment made with it is still found and refunded.
func (m *Module) cancelOpenInvoices(ctx context.Context, tenantID, eventID, userID string) {
	if !m.paymentsEnabled() {
		return
	}
	pctx := platform(ctx)
	open, err := m.openInvoices(pctx, m.db, tenantID, eventID, userID)
	if err != nil {
		return
	}
	for _, o := range open {
		if err := m.wire.cancel(ctx, o.invoice); err != nil {
			slog.Warn("events: wire cancel after withdrawal failed; the invoice stays open", "payment_id", o.id, "error", err)
			continue
		}
		_, _ = m.db.Exec(pctx, `UPDATE events_payments SET status='cancelled' WHERE id=$1 AND status='pending'`, o.id)
	}
}

// markPaid is PUT /api/v1/events/{id}/attendance/{userID}/paid (events.manage),
// body {paid, note}: the organiser records a ticket paid another way, or takes
// that record back. A reason is required either way. A ticket paid through
// QPay is not taken back here — that money is refunded through QPay.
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
	if !in.Paid {
		var online bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM events_payments
			WHERE tenant_id=$1 AND event_id=$2 AND user_id=$3 AND status='paid')`, claims.WorkspaceID, id, userID).Scan(&online); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not record the payment")
			return
		}
		if online {
			nexus.Error(w, http.StatusConflict, ErrPaidOnline)
			return
		}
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

// ErrPaidOnline: a QPay payment is refunded through QPay, not unmarked here.
const ErrPaidOnline = "this ticket was paid through QPay; refund it there"

// TicketPaymentRow is one line of the organiser's payment list.
type TicketPaymentRow struct {
	ID          string     `json:"id"`
	UserID      string     `json:"user_id"`
	Name        string     `json:"name"`
	Amount      int        `json:"amount"`
	Status      string     `json:"status"`
	RefundNote  string     `json:"refund_note"`
	CreatedAt   time.Time  `json:"created_at"`
	PaidAt      *time.Time `json:"paid_at"`
	GuestBranch string     `json:"guest_branch"`
}

// payments is GET /api/v1/events/{id}/payments (events.manage): every
// invoice of the event, paid ones first, with what needs a refund.
func (m *Module) payments(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := m.loadEvent(r.Context(), claims.WorkspaceID, claims.UserID, id); err != nil {
		eventError(w, err)
		return
	}
	rows, err := m.db.Query(r.Context(), `SELECT p.id::text, p.user_id::text,
		       COALESCE(u.name, g.name, ''), p.amount, p.status, p.refund_note, p.created_at, p.paid_at,
		       CASE WHEN a.member_tenant_id IS NOT NULL AND a.member_tenant_id <> a.tenant_id
		            THEN COALESCE(workspace.events_branch_name(a.member_tenant_id), '') ELSE '' END
		  FROM events_payments p
		  LEFT JOIN events_attendance a ON a.event_id = p.event_id AND a.user_id = p.user_id AND a.tenant_id = p.tenant_id
		  LEFT JOIN registry.users u ON u.id = p.user_id
		  LEFT JOIN LATERAL workspace.events_payer_contact(p.event_id, p.user_id) g ON true
		 WHERE p.tenant_id=$1 AND p.event_id=$2
		 ORDER BY CASE p.status WHEN 'paid' THEN 0 WHEN 'pending' THEN 1 ELSE 2 END, p.created_at DESC
		 LIMIT 2000`, claims.WorkspaceID, id)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not list the payments")
		return
	}
	defer rows.Close()
	list := make([]TicketPaymentRow, 0, 32)
	total := 0
	for rows.Next() {
		var p TicketPaymentRow
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.Amount, &p.Status, &p.RefundNote, &p.CreatedAt, &p.PaidAt, &p.GuestBranch); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not list the payments")
			return
		}
		if p.Status == "paid" && p.RefundNote == "" {
			total += p.Amount
		}
		list = append(list, p)
	}
	if rows.Err() != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not list the payments")
		return
	}
	nexus.JSON(w, http.StatusOK, map[string]any{"payments": list, "total_paid": total})
}

// checkPayments is POST /api/v1/events/{id}/payments/check (events.manage):
// asks QPay about every open invoice of the event — for the member who paid
// and closed the app before it noticed.
func (m *Module) checkPayments(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := m.loadEvent(r.Context(), claims.WorkspaceID, claims.UserID, id); err != nil {
		eventError(w, err)
		return
	}
	open, err := m.openInvoices(platform(r.Context()), m.db, claims.WorkspaceID, id, "")
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not check the payments")
		return
	}
	settled, err := m.settleOpen(r.Context(), open)
	if err != nil && !errors.Is(err, errPaymentsDisabled) {
		slog.Warn("events: wire check of the event's invoices failed", "event_id", id, "error", err)
		nexus.Error(w, http.StatusBadGateway, "QPay could not be reached; try again")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.ticket.check_all", id,
		map[string]any{"open": len(open), "settled": settled})
	nexus.JSON(w, http.StatusOK, map[string]any{"checked": len(open), "settled": settled})
}
