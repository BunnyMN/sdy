"use client";

/**
 * Тасалбарын төлбөр — зохион байгуулагчийн жагсаалт (events 1.9.0).
 *
 * Нэхэмжлэх бүр: хэн, хэд, төлөв. QPay-ээр төлөгдсөн ч бүртгэлгүй (цуцалсны
 * дараа төлсөн) эсвэл давхар төлбөр «Буцаан олгох» гэж тодорно — тэр мөнгийг
 * QPay-ээр буцаана. «QPay-ээс бүгдийг шалгах» нь апп-аа хаасан хүний төлбөрийг
 * олж бүртгэнэ.
 */

import { useCallback, useEffect, useState } from "react";
import { RefreshCw, Wallet } from "lucide-react";

import { extrasApi, type TicketPaymentRow } from "@/lib/api/events";
import { useI18n } from "@/lib/i18n";
import { Panel, Chip, ErrorNote } from "@/components/module/kit";
import { useErrorMessage } from "@/lib/useErrorMessage";

const tone: Record<TicketPaymentRow["status"], "emerald" | "amber" | "slate"> = {
  paid: "emerald",
  pending: "amber",
  cancelled: "slate",
};

export default function EventPayments({ eventID, onSettled }: { eventID: string; onSettled?: () => void }) {
  const { t } = useI18n();
  const errorMessage = useErrorMessage();
  const [rows, setRows] = useState<TicketPaymentRow[] | null>(null);
  const [total, setTotal] = useState(0);
  const [failed, setFailed] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    try {
      const answer = await extrasApi.payments(eventID);
      setRows(answer.payments);
      setTotal(answer.total_paid);
      setFailed("");
    } catch (err: unknown) {
      setFailed(errorMessage(err));
    }
  }, [eventID, errorMessage]);

  useEffect(() => { void load(); }, [load]);

  async function checkAll() {
    setBusy(true); setNote(""); setFailed("");
    try {
      const answer = await extrasApi.checkPayments(eventID);
      setNote(t("events.payments.checked", { checked: answer.checked, settled: answer.settled }));
      await load();
      if (answer.settled > 0) onSettled?.();
    } catch (err: unknown) {
      setFailed(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const money = (n: number) => `${n.toLocaleString("mn-MN")}₮`;

  return (
    <Panel>
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
        <h2 className="inline-flex items-center gap-2 text-sm font-semibold text-foreground">
          <Wallet aria-hidden="true" className="h-4 w-4" /> {t("events.payments.title")}
          <span className="font-normal text-muted tabular-nums">· {t("events.payments.total", { amount: money(total) })}</span>
        </h2>
        <button type="button" disabled={busy} onClick={() => void checkAll()}
          className="inline-flex min-h-11 items-center gap-1.5 rounded-lg border border-line px-3 text-xs font-semibold text-muted hover:text-foreground disabled:opacity-50">
          <RefreshCw aria-hidden="true" className={`h-3.5 w-3.5 ${busy ? "animate-spin" : ""}`} /> {t("events.payments.check")}
        </button>
      </header>
      {failed && <div className="px-4 pt-3"><ErrorNote>{failed}</ErrorNote></div>}
      {note && <p className="px-4 pt-3 text-xs text-muted" role="status">{note}</p>}
      {rows === null ? null : rows.length === 0 ? (
        <p className="p-6 text-center text-sm text-muted">{t("events.payments.empty")}</p>
      ) : (
        <ul className="divide-y divide-line">
          {rows.map((p) => (
            <li key={p.id} className="flex flex-wrap items-center gap-3 px-4 py-2.5 text-sm">
              <span className="min-w-0 flex-1">
                <strong className="block truncate text-foreground">{p.name || p.user_id.slice(0, 8)}</strong>
                <span className="text-xs text-muted tabular-nums">
                  {new Date(p.paid_at ?? p.created_at).toLocaleString("mn-MN")}
                  {p.guest_branch ? ` · ${p.guest_branch}` : ""}
                </span>
              </span>
              <span className="tabular-nums text-foreground">{money(p.amount)}</span>
              <Chip tone={tone[p.status]}>{t(`events.payments.status.${p.status}`)}</Chip>
              {p.refund_note && <Chip tone="rose">{t("events.payments.refund")}: {p.refund_note}</Chip>}
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}
