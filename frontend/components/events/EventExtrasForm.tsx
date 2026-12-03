"use client";

/**
 * «Нэмэлт тохиргоо» (events 1.9.0): the organiser sets the programme, the
 * photo album link, the ticket price and the raffle's number range. Folded
 * away by default — it is set up once, not used during the event.
 */

import { useId, useState } from "react";
import { ArrowDown, ArrowUp, Plus, Settings2, Trash2 } from "lucide-react";

import { extrasApi, type AgendaItem, type EventRecord } from "@/lib/api/events";
import { useI18n } from "@/lib/i18n";
import { useErrorMessage } from "@/lib/useErrorMessage";
import { addAgendaRow, buildExtras, moveAgendaRow, removeAgendaRow, updateAgendaRow } from "@/lib/eventExtras";
import { ErrorNote, Panel } from "@/components/module/kit";
import { fieldClass } from "@/components/ui";

const text = (n: number | null | undefined) => (n === null || n === undefined ? "" : String(n));

export default function EventExtrasForm({ event, onSaved }: { event: EventRecord; onSaved: (next: EventRecord) => void }) {
  const { t } = useI18n();
  const errorMessage = useErrorMessage();
  const formID = useId();
  const [agenda, setAgenda] = useState<AgendaItem[]>(event.agenda ?? []);
  const [photosUrl, setPhotosUrl] = useState(event.photos_url ?? "");
  const [ticketPrice, setTicketPrice] = useState(event.ticket_price ? String(event.ticket_price) : "");
  const [raffleFrom, setRaffleFrom] = useState(text(event.raffle_from));
  const [raffleTo, setRaffleTo] = useState(text(event.raffle_to));
  const [failed, setFailed] = useState("");
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setFailed(""); setSaved(false);
    const built = buildExtras({ agenda, photosUrl, ticketPrice, raffleFrom, raffleTo });
    if (built.problem) { setFailed(t(`events.extras.problem.${built.problem}`)); return; }
    setBusy(true);
    try {
      const next = await extrasApi.save(event.id, built.input);
      setAgenda(next.agenda ?? built.input.agenda);
      setSaved(true);
      onSaved(next);
    } catch (err) { setFailed(errorMessage(err)); }
    finally { setBusy(false); }
  }

  const label = "block text-xs font-semibold text-muted mb-1";
  const icon = "grid h-11 w-11 shrink-0 place-items-center rounded-md border border-line text-muted hover:text-foreground disabled:opacity-40";
  return (
    <Panel>
      <details>
        <summary className="flex min-h-11 cursor-pointer items-center gap-2 px-4 py-3 text-sm font-semibold text-foreground">
          <Settings2 aria-hidden="true" className="h-4 w-4" />{t("events.extras.title")}
        </summary>
        <form onSubmit={submit} className="space-y-5 border-t border-line p-4">
          <p className="text-xs text-muted">{t("events.extras.hint")}</p>

          <fieldset className="space-y-2">
            <legend className={label}>{t("events.extras.agenda")}</legend>
            {agenda.length === 0 && <p className="text-sm text-muted">{t("events.extras.agenda_empty")}</p>}
            {agenda.map((row, i) => (
              <div key={i} role="group" aria-label={t("events.extras.row", { n: i + 1 })}
                className="grid gap-2 rounded-md border border-line bg-surface-2 p-2 sm:grid-cols-[6rem_1fr_1fr_auto]">
                <label><span className={label}>{t("events.extras.agenda_time")}</span>
                  <input maxLength={20} placeholder="18:00" value={row.time} onChange={(e) => setAgenda(updateAgendaRow(agenda, i, { time: e.target.value }))} className={`${fieldClass} w-full min-h-11 tabular-nums`} /></label>
                <label><span className={label}>{t("events.extras.agenda_title")}</span>
                  <input maxLength={200} value={row.title} onChange={(e) => setAgenda(updateAgendaRow(agenda, i, { title: e.target.value }))} className={`${fieldClass} w-full min-h-11`} /></label>
                <label><span className={label}>{t("events.extras.agenda_note")}</span>
                  <input maxLength={500} value={row.note} onChange={(e) => setAgenda(updateAgendaRow(agenda, i, { note: e.target.value }))} className={`${fieldClass} w-full min-h-11`} /></label>
                <span className="flex items-end gap-1">
                  <button type="button" disabled={i === 0} onClick={() => setAgenda(moveAgendaRow(agenda, i, -1))} aria-label={`${t("events.extras.move_up")} ${i + 1}`} className={icon}><ArrowUp aria-hidden="true" className="h-4 w-4" /></button>
                  <button type="button" disabled={i === agenda.length - 1} onClick={() => setAgenda(moveAgendaRow(agenda, i, 1))} aria-label={`${t("events.extras.move_down")} ${i + 1}`} className={icon}><ArrowDown aria-hidden="true" className="h-4 w-4" /></button>
                  <button type="button" onClick={() => setAgenda(removeAgendaRow(agenda, i))} aria-label={`${t("events.extras.remove_row")} ${i + 1}`} className={icon}><Trash2 aria-hidden="true" className="h-4 w-4" /></button>
                </span>
              </div>
            ))}
            <button type="button" onClick={() => setAgenda(addAgendaRow(agenda))}
              className="inline-flex min-h-11 items-center gap-1.5 rounded-lg border border-line px-3 text-xs font-semibold text-muted hover:text-foreground">
              <Plus aria-hidden="true" className="h-3.5 w-3.5" />{t("events.extras.add_row")}
            </button>
          </fieldset>

          <div className="grid gap-4 sm:grid-cols-2">
            <div className="sm:col-span-2">
              <label htmlFor={`${formID}-photos`} className={label}>{t("events.extras.photos_url")}</label>
              <input id={`${formID}-photos`} type="url" inputMode="url" maxLength={500} placeholder="https://" value={photosUrl} onChange={(e) => setPhotosUrl(e.target.value)} className={`${fieldClass} min-h-11`} />
            </div>
            <div>
              <label htmlFor={`${formID}-price`} className={label}>{t("events.extras.ticket_price")}</label>
              <input id={`${formID}-price`} type="number" min={0} max={100000000} step={1} inputMode="numeric" value={ticketPrice} onChange={(e) => setTicketPrice(e.target.value)} className={`${fieldClass} min-h-11 tabular-nums`} aria-describedby={`${formID}-price-hint`} />
              <p id={`${formID}-price-hint`} className="mt-1 text-xs text-muted">{t("events.extras.ticket_hint")}</p>
            </div>
            <fieldset aria-describedby={`${formID}-raffle-hint`}>
              <legend className={label}>{t("events.extras.raffle")}</legend>
              <div className="grid grid-cols-2 gap-2">
                <label><span className="mb-1 block text-2xs text-muted">{t("events.extras.raffle_from")}</span>
                  <input type="number" min={0} max={999999} step={1} inputMode="numeric" value={raffleFrom} onChange={(e) => setRaffleFrom(e.target.value)} className={`${fieldClass} min-h-11 tabular-nums`} /></label>
                <label><span className="mb-1 block text-2xs text-muted">{t("events.extras.raffle_to")}</span>
                  <input type="number" min={0} max={999999} step={1} inputMode="numeric" value={raffleTo} onChange={(e) => setRaffleTo(e.target.value)} className={`${fieldClass} min-h-11 tabular-nums`} /></label>
              </div>
              <p id={`${formID}-raffle-hint`} className="mt-1 text-xs text-muted">{t("events.extras.raffle_hint")}</p>
            </fieldset>
          </div>

          {failed && <ErrorNote>{failed}</ErrorNote>}
          {saved && <p role="status" className="text-sm text-success">{t("events.extras.saved")}</p>}
          <button disabled={busy} aria-busy={busy || undefined} className="min-h-11 rounded-lg bg-accent px-4 text-sm font-semibold text-on-accent disabled:opacity-50">
            {t("events.extras.save")}
          </button>
        </form>
      </details>
    </Panel>
  );
}
