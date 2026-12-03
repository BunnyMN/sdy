"use client";

/**
 * A participant's table (events 1.9.0), edited in the organiser's list: saved
 * when the field loses focus or on Enter, only if it changed. "" clears it.
 */

import { useState } from "react";

import { extrasApi } from "@/lib/api/events";
import { useI18n } from "@/lib/i18n";
import { fieldClass } from "@/components/ui";

/** Key it by the server's seat, so a reload that brings another value starts it afresh. */
export default function SeatInput({ eventID, userID, name, seat, onError }: {
  eventID: string; userID: string; name: string; seat: string; onError: (err: unknown) => void;
}) {
  const { t } = useI18n();
  const [value, setValue] = useState(seat);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(seat);

  async function save() {
    const next = value.trim();
    if (next === saved || saving) { setValue(next); return; }
    setSaving(true);
    try {
      const r = await extrasApi.seat(eventID, userID, next);
      setSaved(r.seat); setValue(r.seat);
    } catch (err) {
      setValue(saved); onError(err);
    } finally { setSaving(false); }
  }

  return (
    <label className="flex items-center gap-1.5 text-xs text-muted">
      <span>{t("events.participant.seat")}</span>
      <input value={value} maxLength={32} disabled={saving} aria-busy={saving || undefined}
        aria-label={t("events.participant.seat_of", { name })}
        onChange={(e) => setValue(e.target.value)} onBlur={() => void save()}
        onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); void save(); } }}
        className={`${fieldClass} min-h-11 w-20 tabular-nums`} />
    </label>
  );
}
