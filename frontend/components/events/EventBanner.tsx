"use client";

/**
 * Арга хэмжээний баннер зураг (events 1.10.0).
 *
 * The picture is drawn whole over a blurred, filled copy of itself, so a
 * square poster and a wide photo both fit the same frame without being cut.
 * Its URL names the version, so the browser may keep it.
 */

import { useRef, useState } from "react";
import { ImagePlus, Trash2 } from "lucide-react";

import { bannerUrl, extrasApi, type EventRecord } from "@/lib/api/events";
import { useI18n } from "@/lib/i18n";
import { useErrorMessage } from "@/lib/useErrorMessage";
import { ErrorNote, Panel } from "@/components/module/kit";
import { useConfirm } from "@/components/ui";

export function EventBanner({ event, height = 220, rounded = true }: { event: EventRecord; height?: number; rounded?: boolean }) {
  if (!event.banner_version) return null;
  const src = bannerUrl(event.id, event.banner_version);
  return (
    <div className={`relative w-full overflow-hidden bg-black ${rounded ? "rounded-xl" : ""}`} style={{ height }} aria-hidden="true">
      {/* eslint-disable-next-line @next/next/no-img-element -- a session-authenticated API picture, not a static asset */}
      <img src={src} alt="" className="absolute inset-0 h-full w-full scale-110 object-cover opacity-50 blur-2xl" />
      {/* eslint-disable-next-line @next/next/no-img-element -- as above */}
      <img src={src} alt="" className="relative mx-auto h-full w-auto max-w-full object-contain" />
    </div>
  );
}

/** The organiser's control: add, replace or remove the picture. */
export function EventBannerEditor({ event, onChanged }: { event: EventRecord; onChanged: () => void }) {
  const { t } = useI18n();
  const errorMessage = useErrorMessage();
  const confirm = useConfirm();
  const input = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState("");

  async function upload(file: File) {
    setBusy(true); setFailed("");
    try {
      await extrasApi.uploadBanner(event.id, file);
      onChanged();
    } catch (err: unknown) {
      setFailed(errorMessage(err));
    } finally {
      setBusy(false);
      if (input.current) input.current.value = "";
    }
  }

  async function remove() {
    if (!(await confirm({ title: t("events.banner.remove_confirm"), confirmLabel: t("events.banner.remove"), tone: "danger" }))) return;
    setBusy(true); setFailed("");
    try {
      await extrasApi.removeBanner(event.id);
      onChanged();
    } catch (err: unknown) {
      setFailed(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const btn = "inline-flex min-h-11 items-center gap-2 rounded-lg border border-line px-4 text-sm font-semibold text-muted hover:text-foreground disabled:opacity-50";
  return (
    <Panel className="space-y-3 p-4">
      <h2 className="flex items-center gap-2 text-sm font-semibold text-foreground"><ImagePlus aria-hidden="true" className="h-4 w-4" />{t("events.banner.title")}</h2>
      <p className="text-xs text-muted">{t("events.banner.hint")}</p>
      <input ref={input} type="file" accept="image/jpeg,image/png" className="sr-only" id={`banner-${event.id}`}
        onChange={(e) => { const file = e.target.files?.[0]; if (file) void upload(file); }} />
      <div className="flex flex-wrap gap-2">
        <label htmlFor={`banner-${event.id}`} aria-disabled={busy} className={`${btn} cursor-pointer ${busy ? "pointer-events-none opacity-50" : ""}`}>
          <ImagePlus aria-hidden="true" className="h-4 w-4" />{event.banner_version ? t("events.banner.replace") : t("events.banner.add")}
        </label>
        {!!event.banner_version && (
          <button type="button" disabled={busy} onClick={() => void remove()} className={btn}>
            <Trash2 aria-hidden="true" className="h-4 w-4" />{t("events.banner.remove")}
          </button>
        )}
      </div>
      {failed && <ErrorNote>{failed}</ErrorNote>}
    </Panel>
  );
}
