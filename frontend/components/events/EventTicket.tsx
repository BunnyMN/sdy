"use client";

/**
 * «Миний тасалбар» (events 1.9.0): the caller's ticket payment, table and
 * raffle number on one card, read mostly from a phone at the door.
 *
 * Paying asks the API for a QPay invoice (the same pending one for 30
 * minutes), shows its QR and the bank apps' links, and asks every few seconds
 * whether it was paid while the panel stays open and the tab is visible.
 */

import { useCallback, useEffect, useRef, useState } from "react";
import { QRCodeSVG } from "qrcode.react";
import { Armchair, CreditCard, ExternalLink, RefreshCw, Ticket, X } from "lucide-react";

import { eventsApi, extrasApi, type EventRecord, type TicketPayment } from "@/lib/api/events";
import { useI18n } from "@/lib/i18n";
import { useErrorMessage } from "@/lib/useErrorMessage";
import { formatMoney } from "@/lib/datetime";
import { isSafeAppLink } from "@/lib/eventExtras";
import { Chip, ErrorNote, Panel } from "@/components/module/kit";

const POLL_EVERY = 4_000;

/** Whether the card has anything to say for this event. */
export function hasTicketCard(event: EventRecord): boolean {
  return (event.ticket_price ?? 0) > 0 || !!event.my_seat || event.my_raffle_number != null
    || (event.raffle_from != null && !!event.my_status);
}

export default function EventTicket({ event, onPaid }: { event: EventRecord; onPaid: () => Promise<void> | void }) {
  const { t } = useI18n();
  const errorMessage = useErrorMessage();
  const price = event.ticket_price ?? 0;
  const [paying, setPaying] = useState(false);
  const [buying, setBuying] = useState(false);
  const [buyFailed, setBuyFailed] = useState("");
  const full = event.capacity != null && event.registered >= event.capacity;
  const canBuy = price > 0 && !event.my_status && event.status === "planned" && !full;

  // «Тасалбар авах»: registering and paying in one tap — the registration
  // first (the invoice needs it), then the payment panel opens.
  async function buy() {
    setBuying(true); setBuyFailed("");
    try {
      await eventsApi.register(event.id);
      setPaying(true);
      await onPaid();
    } catch (err: unknown) {
      setBuyFailed(errorMessage(err));
      // Full or closed meanwhile: show the event as it is now.
      await onPaid();
    } finally {
      setBuying(false);
    }
  }

  return (
    <Panel className="p-4 space-y-3">
      <h2 className="flex items-center gap-2 text-sm font-semibold text-foreground"><Ticket aria-hidden="true" className="h-4 w-4" />{t("events.ticket.title")}</h2>
      {price > 0 && <div className="flex flex-wrap items-center gap-3">
        <span className="text-sm text-muted">{t("events.ticket.price")}: <strong className="text-foreground tabular-nums">{formatMoney(price)}</strong></span>
        {event.my_paid ? <Chip tone="emerald">{t("events.ticket.paid")}</Chip> : <Chip tone="amber">{t("events.ticket.unpaid")}</Chip>}
        {!event.my_paid && event.my_status && event.status !== "cancelled" && !paying && (
          <button type="button" onClick={() => setPaying(true)}
            className="inline-flex min-h-11 items-center gap-2 rounded-lg bg-accent px-4 text-sm font-semibold text-on-accent">
            <CreditCard aria-hidden="true" className="h-4 w-4" />{t("events.ticket.pay")}
          </button>
        )}
      </div>}
      {canBuy && !paying && (
        <button type="button" disabled={buying} onClick={() => void buy()}
          className="inline-flex min-h-12 w-full items-center justify-center gap-2 rounded-lg bg-accent px-4 text-base font-semibold text-on-accent disabled:opacity-50">
          <Ticket aria-hidden="true" className="h-5 w-5" />{t("events.ticket.buy", { price: formatMoney(price) })}
        </button>
      )}
      {buyFailed && <ErrorNote>{buyFailed}</ErrorNote>}
      {price > 0 && !event.my_paid && !event.my_status && !canBuy && <p className="text-sm text-muted">{t("events.ticket.register_first")}</p>}
      {paying && !event.my_paid && <PaymentPanel eventID={event.id} onClose={() => setPaying(false)} onPaid={async () => { setPaying(false); await onPaid(); }} />}

      {event.my_seat && <p className="flex items-center gap-2 text-base font-semibold text-foreground">
        <Armchair aria-hidden="true" className="h-5 w-5 text-accent" />{t("events.ticket.seat", { seat: event.my_seat })}
      </p>}
      {event.my_raffle_number != null
        ? <p className="text-base font-semibold text-foreground tabular-nums">{t("events.ticket.raffle", { number: event.my_raffle_number })}</p>
        : event.raffle_from != null && event.my_status ? <p className="text-sm text-muted">{t("events.ticket.raffle_pending")}</p> : null}
    </Panel>
  );
}

function PaymentPanel({ eventID, onClose, onPaid }: { eventID: string; onClose: () => void; onPaid: () => Promise<void> }) {
  const { t } = useI18n();
  const errorMessage = useErrorMessage();
  const [payment, setPayment] = useState<TicketPayment | null>(null);
  const [failed, setFailed] = useState("");
  const [note, setNote] = useState("");
  const [checking, setChecking] = useState(false);
  const done = useRef(false);

  const finish = useCallback(async () => {
    if (done.current) return;
    done.current = true;
    await onPaid();
  }, [onPaid]);

  const start = useCallback(async () => {
    setFailed("");
    try {
      const invoice = await extrasApi.pay(eventID);
      setPayment(invoice);
      if (invoice.status === "paid") await finish();
    } catch (err) { setFailed(errorMessage(err)); }
  }, [eventID, errorMessage, finish]);

  useEffect(() => { void start(); }, [start]);

  // Ask quietly every few seconds while the invoice is showing; a failed ask
  // is left for the next tick rather than put in front of the member.
  useEffect(() => {
    if (!payment || payment.status === "paid") return;
    let live = true;
    const timer = window.setInterval(() => {
      if (document.visibilityState !== "visible") return;
      extrasApi.checkPayment(eventID).then((r) => { if (live && r.paid) void finish(); }).catch(() => undefined);
    }, POLL_EVERY);
    return () => { live = false; window.clearInterval(timer); };
  }, [payment, eventID, finish]);

  async function check() {
    setChecking(true); setFailed(""); setNote("");
    try {
      if ((await extrasApi.checkPayment(eventID)).paid) await finish();
      else setNote(t("events.ticket.not_yet"));
    } catch (err) { setFailed(errorMessage(err)); }
    finally { setChecking(false); }
  }

  const links = payment?.urls?.filter((u) => u.link && isSafeAppLink(u.link)) ?? [];
  return (
    <div className="space-y-3 rounded-lg border border-line bg-surface-2 p-3">
      <div className="flex items-start justify-between gap-2">
        {payment ? <p className="text-sm font-semibold text-foreground tabular-nums">{t("events.ticket.amount", { amount: formatMoney(payment.amount) })}</p> : <span />}
        <button type="button" onClick={onClose} aria-label={t("events.ticket.close")} className="grid h-11 w-11 shrink-0 place-items-center rounded-md border border-line">
          <X aria-hidden="true" className="h-4 w-4" />
        </button>
      </div>
      {failed && <ErrorNote>{failed}</ErrorNote>}
      {!payment && !failed && <p role="status" className="text-sm text-muted">…</p>}
      {failed && !payment && <button type="button" onClick={() => void start()} className="min-h-11 rounded-lg border border-input px-4 text-sm">{t("membership.retry")}</button>}
      {payment && <>
        <p className="text-sm text-muted">{t("events.ticket.scan")}</p>
        {payment.qr_text && <div className="flex justify-center">
          <div role="img" aria-label={t("events.ticket.qr_label")} className="rounded-xl bg-white p-3">
            <QRCodeSVG value={payment.qr_text} size={220} marginSize={2} />
          </div>
        </div>}
        {links.length > 0 && <div className="space-y-2">
          <h3 className="text-xs font-semibold text-muted">{t("events.ticket.banks")}</h3>
          <ul className="grid grid-cols-2 gap-2 sm:grid-cols-3">
            {links.map((u) => <li key={`${u.name}-${u.link}`}>
              <a href={u.link} className="flex min-h-11 items-center gap-2 rounded-lg border border-line bg-surface px-2 py-1.5 text-sm font-medium text-foreground">
                {/* eslint-disable-next-line @next/next/no-img-element -- QPay's bank logos come from its own CDN */}
                {u.logo && <img src={u.logo} alt="" className="h-7 w-7 shrink-0 rounded" loading="lazy" />}
                <span className="min-w-0 break-words">{u.description || u.name}</span>
              </a>
            </li>)}
          </ul>
        </div>}
        {payment.short_url && <a href={payment.short_url} target="_blank" rel="noopener noreferrer" className="inline-flex min-h-11 items-center gap-2 text-sm font-semibold text-accent underline">
          <ExternalLink aria-hidden="true" className="h-4 w-4" />{t("events.ticket.short_url")}
        </a>}
        <p role="status" className="text-sm text-muted">{note || t("events.ticket.waiting")}</p>
        <button type="button" disabled={checking} aria-busy={checking || undefined} onClick={() => void check()}
          className="inline-flex min-h-11 items-center gap-2 rounded-lg border border-line px-4 text-sm font-semibold disabled:opacity-50">
          <RefreshCw aria-hidden="true" className={`h-4 w-4${checking ? " animate-spin" : ""}`} />{t("events.ticket.check")}
        </button>
      </>}
    </div>
  );
}
