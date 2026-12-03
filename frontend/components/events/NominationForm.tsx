"use client";

/**
 * The organiser's form for one nomination (events 1.9.0): title, description,
 * order and nominee rows. Once anyone has voted the server keeps the nominees
 * as they were, so the rows are shown but locked.
 */

import { useId, useState } from "react";
import { Plus, Trash2 } from "lucide-react";

import type { Nomination, NominationInput } from "@/lib/api/events";
import { useI18n } from "@/lib/i18n";
import { cleanNominees, isHttpsUrl, type NomineeRow } from "@/lib/eventExtras";
import { ErrorNote } from "@/components/module/kit";
import { fieldClass } from "@/components/ui";

const blankRow: NomineeRow = { name: "", description: "", photo_url: "" };

export default function NominationForm({ initial, position, busy, onSave, onCancel }: {
  initial?: Nomination;
  /** The order a new nomination takes. */
  position: number;
  busy: boolean;
  onSave: (input: NominationInput) => Promise<void>;
  onCancel: () => void;
}) {
  const { t } = useI18n();
  const formID = useId();
  const locked = !!initial?.nominees.some((n) => (n.votes ?? 0) > 0) || !!initial?.my_vote;
  const [title, setTitle] = useState(initial?.title ?? "");
  const [description, setDescription] = useState(initial?.description ?? "");
  const [order, setOrder] = useState(String(initial?.position ?? position));
  const [rows, setRows] = useState<NomineeRow[]>(
    initial?.nominees.length
      ? initial.nominees.map((n) => ({ name: n.name, description: n.description, photo_url: n.photo_url }))
      : [{ ...blankRow }, { ...blankRow }],
  );
  const [problem, setProblem] = useState("");

  function patch(index: number, change: Partial<NomineeRow>) {
    setRows((list) => list.map((r, i) => (i === index ? { ...r, ...change } : r)));
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setProblem("");
    const { nominees, nameless } = cleanNominees(rows);
    if (nameless) { setProblem(t("events.nominations.nameless")); return; }
    if (nominees.some((n) => n.photo_url && !isHttpsUrl(n.photo_url))) { setProblem(t("events.nominations.photo_bad")); return; }
    const status = initial?.status ?? "draft";
    if (status !== "draft" && nominees.length < 2) { setProblem(t("events.nominations.need_two")); return; }
    await onSave({ title: title.trim(), description: description.trim(), position: Number(order) || 0, status, nominees });
  }

  const label = "text-xs font-semibold text-muted";
  return (
    <form onSubmit={submit} className="space-y-3 rounded-lg border border-line bg-surface-2 p-3">
      <div className="grid gap-3 sm:grid-cols-4">
        <label className="space-y-1 sm:col-span-3"><span className={label}>{t("events.nominations.field.title")}</span>
          <input required maxLength={200} value={title} onChange={(e) => setTitle(e.target.value)} className={`${fieldClass} w-full min-h-11`} /></label>
        <label className="space-y-1"><span className={label}>{t("events.nominations.field.position")}</span>
          <input type="number" min={0} max={10000} value={order} onChange={(e) => setOrder(e.target.value)} className={`${fieldClass} w-full min-h-11 tabular-nums`} /></label>
        <label className="space-y-1 sm:col-span-4"><span className={label}>{t("events.nominations.field.description")}</span>
          <textarea maxLength={2000} rows={2} value={description} onChange={(e) => setDescription(e.target.value)} className={`${fieldClass} w-full`} /></label>
      </div>

      <fieldset className="space-y-2" disabled={locked}>
        <legend className={label}>{t("events.nominations.nominees")}</legend>
        {locked && <p className="text-xs text-muted">{t("events.nominations.locked")}</p>}
        {rows.map((row, i) => (
          <div key={i} role="group" aria-labelledby={`${formID}-n${i}`} className="grid gap-2 rounded-md border border-line bg-surface p-2 sm:grid-cols-[1fr_1fr_1fr_auto]">
            <span id={`${formID}-n${i}`} className="sr-only">{t("events.nominations.nominee", { n: i + 1 })}</span>
            <label className="space-y-1"><span className={label}>{t("events.nominations.nominee_name")}</span>
              <input maxLength={200} value={row.name} onChange={(e) => patch(i, { name: e.target.value })} className={`${fieldClass} w-full min-h-11`} /></label>
            <label className="space-y-1"><span className={label}>{t("events.nominations.nominee_description")}</span>
              <input maxLength={2000} value={row.description} onChange={(e) => patch(i, { description: e.target.value })} className={`${fieldClass} w-full min-h-11`} /></label>
            <label className="space-y-1"><span className={label}>{t("events.nominations.nominee_photo")}</span>
              <input type="url" inputMode="url" maxLength={500} value={row.photo_url} onChange={(e) => patch(i, { photo_url: e.target.value })} className={`${fieldClass} w-full min-h-11`} /></label>
            <button type="button" onClick={() => setRows((list) => list.filter((_, j) => j !== i))} aria-label={`${t("events.nominations.remove_nominee")} ${i + 1}`}
              className="grid h-11 w-11 place-items-center self-end rounded-md border border-line text-muted hover:text-foreground disabled:opacity-50">
              <Trash2 aria-hidden="true" className="h-4 w-4" />
            </button>
          </div>
        ))}
        {rows.length < 50 && <button type="button" onClick={() => setRows((list) => [...list, { ...blankRow }])}
          className="inline-flex min-h-11 items-center gap-1.5 rounded-lg border border-line px-3 text-xs font-semibold text-muted hover:text-foreground disabled:opacity-50">
          <Plus aria-hidden="true" className="h-3.5 w-3.5" />{t("events.nominations.add_nominee")}
        </button>}
      </fieldset>

      {problem && <ErrorNote>{problem}</ErrorNote>}
      <div className="flex gap-2">
        <button disabled={busy || !title.trim()} aria-busy={busy || undefined} className="min-h-11 rounded-lg bg-accent px-4 text-sm font-semibold text-on-accent disabled:opacity-50">{t("events.nominations.save")}</button>
        <button type="button" onClick={onCancel} className="min-h-11 rounded-lg border border-line px-4 text-sm font-semibold text-muted">{t("events.nominations.cancel")}</button>
      </div>
    </form>
  );
}
