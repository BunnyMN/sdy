"use client";

/** Хөтөлбөр ба зургийн цомог (events 1.9.0): what the organiser set, read-only. */

import { Clock, Images } from "lucide-react";

import type { AgendaItem } from "@/lib/api/events";
import { useI18n } from "@/lib/i18n";
import { Panel } from "@/components/module/kit";
import { isHttpsUrl } from "@/lib/eventExtras";

export function EventAgenda({ agenda }: { agenda: AgendaItem[] }) {
  const { t } = useI18n();
  if (agenda.length === 0) return null;
  return (
    <Panel>
      <section aria-labelledby="agenda-title">
        <h2 id="agenda-title" className="flex items-center gap-2 border-b border-line px-4 py-3 text-sm font-semibold text-foreground">
          <Clock aria-hidden="true" className="h-4 w-4" />{t("events.agenda.title")}
        </h2>
        <ol className="divide-y divide-line">
          {agenda.map((item, i) => (
            <li key={i} className="flex gap-3 px-4 py-3">
              <span className="w-14 shrink-0 text-sm font-semibold text-accent tabular-nums">{item.time}</span>
              <span className="min-w-0 flex-1">
                <strong className="block text-sm text-foreground break-words">{item.title}</strong>
                {item.note && <span className="mt-0.5 block whitespace-pre-wrap text-xs text-muted break-words">{item.note}</span>}
              </span>
            </li>
          ))}
        </ol>
      </section>
    </Panel>
  );
}

export function EventPhotos({ url }: { url: string }) {
  const { t } = useI18n();
  if (!url || !isHttpsUrl(url)) return null;
  return (
    <Panel className="flex flex-wrap items-center justify-between gap-3 p-4">
      <h2 className="flex items-center gap-2 text-sm font-semibold text-foreground"><Images aria-hidden="true" className="h-4 w-4" />{t("events.photos.title")}</h2>
      <a href={url} target="_blank" rel="noopener noreferrer"
        className="inline-flex min-h-11 items-center gap-2 rounded-lg bg-accent px-4 text-sm font-semibold text-on-accent">
        {t("events.photos.open")}
      </a>
    </Panel>
  );
}
