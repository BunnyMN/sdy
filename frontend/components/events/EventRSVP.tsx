"use client";

import { useCallback, useEffect, useState } from "react";
import { Copy, Download, Link2, Trash2 } from "lucide-react";
import { rsvpApi, type RSVPAnswer, type RSVPLink, type RSVPResponse } from "@/lib/api/events";
import { useI18n } from "@/lib/i18n";
import { useErrorMessage } from "@/lib/useErrorMessage";
import { formatMoment } from "@/lib/datetime";
import { Panel, Chip, ErrorNote } from "@/components/module/kit";
import { fieldClass, useConfirm } from "@/components/ui";

type Totals = Record<RSVPResponse | "guests", number>;

const btn = "inline-flex min-h-11 items-center gap-1.5 rounded-md border border-input px-3 text-xs font-semibold disabled:opacity-50";

/** A CSV cell: quoted, and a leading formula character defused for spreadsheets. */
function cell(value: string | number): string {
  let text = String(value);
  if (/^[=+\-@]/.test(text)) text = "'" + text;
  return `"${text.replace(/"/g, '""')}"`;
}

/**
 * The organiser's side of public RSVP: open a link for guests who are not
 * members, hand its code to the invitation page, and read who answered.
 */
export default function EventRSVP({ eventID }: { eventID: string }) {
  const { t } = useI18n();
  const errorMessage = useErrorMessage();
  const confirm = useConfirm();
  const [link, setLink] = useState<RSVPLink | null>(null);
  const [answers, setAnswers] = useState<RSVPAnswer[]>([]);
  const [totals, setTotals] = useState<Totals>({ yes: 0, plus1: 0, no: 0, guests: 0 });
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState(false);
  const [slug, setSlug] = useState("");
  const [editing, setEditing] = useState(false);
  // The address is the invitation page's folder (public/urilga/<slug>/), so
  // it is always asked for: a random one would point at a page that does not exist.
  const slugOK = /^[a-z0-9][a-z0-9-]{2,63}$/.test(slug);
  const url = link ? `${typeof window === "undefined" ? "" : window.location.origin}/urilga/${link.token}` : "";

  const load = useCallback(async () => {
    try {
      const got = await rsvpApi.list(eventID);
      // An older server, or one without the route, answers without these.
      setLink(got?.link ?? null); setAnswers(Array.isArray(got?.answers) ? got.answers : []);
      setTotals(Object.assign({ yes: 0, plus1: 0, no: 0, guests: 0 }, got?.totals)); setError("");
    } catch (err) { setError(errorMessage(err)); }
    finally { setLoaded(true); }
  }, [eventID, errorMessage]);

  useEffect(() => { void load(); }, [load]);

  async function act(run: () => Promise<unknown>): Promise<boolean> {
    setBusy(true); setError("");
    try { await run(); await load(); return true; } catch (err) { setError(errorMessage(err)); return false; }
    finally { setBusy(false); }
  }

  async function close() {
    if (!(await confirm({ title: t("events.rsvp.close_confirm"), confirmLabel: t("events.rsvp.close"), tone: "danger" }))) return;
    await act(() => rsvpApi.close(eventID));
  }

  async function remove(a: RSVPAnswer) {
    if (!(await confirm({ title: t("events.rsvp.delete_confirm", { name: a.name }), confirmLabel: t("events.rsvp.delete"), tone: "danger" }))) return;
    await act(() => rsvpApi.remove(eventID, a.id));
  }

  async function copy() {
    if (!link) return;
    try { await navigator.clipboard.writeText(url); setCopied(true); setTimeout(() => setCopied(false), 1800); } catch { /* the code is on screen to copy by hand */ }
  }

  function download() {
    const header = [t("events.rsvp.name"), t("events.rsvp.phone"), t("events.rsvp.answer"), t("events.rsvp.count"), t("events.rsvp.when")];
    const lines = [header, ...answers.map(a => [a.name, a.phone, t(`events.rsvp.${a.response}`), a.guests, formatMoment(a.updated_at)])]
      .map(row => row.map(cell).join(","));
    // The BOM makes Excel read the Cyrillic as UTF-8.
    const blob = new Blob(["﻿" + lines.join("\r\n")], { type: "text/csv;charset=utf-8" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob); a.download = `rsvp-${eventID.slice(0, 8)}.csv`; a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }

  const stats: Array<[string, number]> = [
    [t("events.rsvp.yes"), totals.yes], [t("events.rsvp.plus1"), totals.plus1],
    [t("events.rsvp.no"), totals.no], [t("events.rsvp.guests"), totals.guests],
  ];

  return <Panel>
    <header className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
      <h2 className="flex items-center gap-2 text-sm font-semibold text-foreground">
        <Link2 aria-hidden="true" className="h-4 w-4" />{t("events.rsvp.title")}
        {link && <Chip tone={link.open ? "emerald" : "slate"}>{link.open ? t("events.rsvp.is_open") : t("events.rsvp.is_closed")}</Chip>}
      </h2>
      <span className="flex flex-wrap gap-2">
        {link && !link.open && <button disabled={busy || !loaded} onClick={() => void act(() => rsvpApi.open(eventID))} className={btn}>
          {link ? t("events.rsvp.reopen") : t("events.rsvp.open")}</button>}
        {link?.open && <button disabled={busy} onClick={() => void close()} className={btn}>{t("events.rsvp.close")}</button>}
        {answers.length > 0 && <button onClick={download} className={btn}><Download aria-hidden="true" className="h-3.5 w-3.5" />{t("events.rsvp.csv")}</button>}
      </span>
    </header>
    <div className="space-y-4 p-4">
      <p className="text-sm text-muted">{t("events.rsvp.hint")}</p>
      {error && <ErrorNote>{error}</ErrorNote>}
      {loaded && (!link || editing) && <form className="flex flex-wrap items-end gap-2" onSubmit={e => { e.preventDefault(); void act(() => rsvpApi.open(eventID, slug)).then(ok => { if (ok) setEditing(false); }); }}>
        <label className="block space-y-1">
          <span className="text-xs font-semibold text-muted">{t("events.rsvp.slug")}</span>
          <span className="flex items-center gap-1 text-sm"><span className="text-muted">/urilga/</span>
            <input value={slug} onChange={e => setSlug(e.target.value.toLowerCase().trim())} placeholder="silver-rose"
              maxLength={64} aria-invalid={!slugOK} className={`${fieldClass} w-48`} /></span>
          <span className="block text-xs text-muted">{t("events.rsvp.slug_hint")}</span>
        </label>
        <button disabled={busy || !slugOK} className={btn}>{link ? t("events.rsvp.save") : t("events.rsvp.open")}</button>
        {editing && <button type="button" disabled={busy} onClick={() => setEditing(false)} className={btn}>{t("events.action.cancel")}</button>}
      </form>}
      {link && <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs font-semibold text-muted">{t("events.rsvp.token")}:</span>
        <a href={url} target="_blank" rel="noopener" className="break-all rounded bg-surface-hover px-2 py-1 text-sm underline">{url}</a>
        {!editing && <button type="button" onClick={() => { setSlug(link.token); setEditing(true); }} className={btn}>{t("events.rsvp.change")}</button>}
        <button onClick={() => void copy()} className={btn}><Copy aria-hidden="true" className="h-3.5 w-3.5" />{copied ? t("events.rsvp.copied") : t("events.rsvp.copy")}</button>
      </div>}
      {link && <dl className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        {stats.map(([label, value]) => <div key={label} className="rounded-lg border border-line p-3">
          <dt className="text-xs text-muted">{label}</dt><dd className="text-xl font-semibold tabular-nums">{value}</dd>
        </div>)}
      </dl>}
      {link && (answers.length === 0
        ? <p className="text-sm text-muted">{t("events.rsvp.none")}</p>
        : <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead><tr className="text-left text-xs text-muted">
              <th className="py-2 pr-3">{t("events.rsvp.name")}</th><th className="py-2 pr-3">{t("events.rsvp.phone")}</th>
              <th className="py-2 pr-3">{t("events.rsvp.answer")}</th><th className="py-2 pr-3">{t("events.rsvp.count")}</th>
              <th className="py-2 pr-3">{t("events.rsvp.when")}</th><th className="py-2"><span className="sr-only">{t("events.rsvp.delete")}</span></th>
            </tr></thead>
            <tbody>{answers.map(a => <tr key={a.id} className="border-t border-line">
              <td className="py-2 pr-3">{a.name}</td>
              <td className="py-2 pr-3 tabular-nums"><a href={`tel:${a.phone}`} className="underline">{a.phone}</a></td>
              <td className="py-2 pr-3">{t(`events.rsvp.${a.response}`)}</td>
              <td className="py-2 pr-3 tabular-nums">{a.guests}</td>
              <td className="py-2 pr-3 text-muted">{formatMoment(a.updated_at)}</td>
              <td className="py-2 text-right"><button disabled={busy} onClick={() => void remove(a)} aria-label={`${t("events.rsvp.delete")}: ${a.name}`} className={btn}><Trash2 aria-hidden="true" className="h-3.5 w-3.5" /></button></td>
            </tr>)}</tbody>
          </table>
        </div>)}
    </div>
  </Panel>;
}
