"use client";

/**
 * Сугалаа (events 1.9.0). A member sees their number and what has been
 * drawn, their own number marked; an organiser also draws, and can put the
 * latest number on the whole screen for a projector. Read again every ten
 * seconds while the tab is visible, so the room's phones follow the draws.
 */

import { useCallback, useEffect, useRef, useState } from "react";
import { Dices, Maximize2, PartyPopper, X } from "lucide-react";

import { extrasApi, type Raffle, type RaffleDraw } from "@/lib/api/events";
import { useI18n } from "@/lib/i18n";
import { useErrorMessage } from "@/lib/useErrorMessage";
import { formatMoment } from "@/lib/datetime";
import { latestDraw, myWins } from "@/lib/eventExtras";
import { ErrorNote, Panel } from "@/components/module/kit";
import { LoadingBlock, fieldClass, useDialogFocus } from "@/components/ui";

const REFRESH_EVERY = 10_000;

export default function EventRaffle({ eventID }: { eventID: string }) {
  const { t } = useI18n();
  const errorMessage = useErrorMessage();
  const [raffle, setRaffle] = useState<Raffle | null>(null);
  const [failed, setFailed] = useState("");
  const [prize, setPrize] = useState("");
  const [busy, setBusy] = useState(false);
  const [big, setBig] = useState(false);

  const load = useCallback(async () => {
    try { setRaffle(await extrasApi.raffle(eventID)); setFailed(""); }
    catch (err) { setFailed(errorMessage(err)); }
  }, [eventID, errorMessage]);

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => { if (document.visibilityState === "visible") void load(); }, REFRESH_EVERY);
    return () => window.clearInterval(timer);
  }, [load]);

  async function draw(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true); setFailed("");
    try {
      await extrasApi.draw(eventID, prize.trim());
      setPrize("");
      await load();
    } catch (err) { setFailed(errorMessage(err)); }
    finally { setBusy(false); }
  }

  if (!raffle) return failed ? <ErrorNote>{failed}</ErrorNote> : <LoadingBlock rows={1} />;
  if (!raffle.enabled) return null;

  const draws = raffle.draws ?? [];
  const latest = latestDraw(draws);
  const won = myWins(draws, raffle.my_number);
  return (
    <Panel>
      <section aria-labelledby="raffle-title" className="space-y-4 p-4">
        <header className="flex flex-wrap items-baseline justify-between gap-2">
          <h2 id="raffle-title" className="flex items-center gap-2 text-sm font-semibold text-foreground"><Dices aria-hidden="true" className="h-4 w-4" />{t("events.raffle.title")}</h2>
          {raffle.from != null && raffle.to != null && <span className="text-xs text-muted tabular-nums">{t("events.raffle.range", { from: raffle.from, to: raffle.to })}</span>}
        </header>

        {raffle.my_number != null
          ? <p className="text-lg font-semibold text-foreground tabular-nums">{t("events.raffle.mine", { number: raffle.my_number })}</p>
          : !raffle.can_draw && <p className="text-sm text-muted">{t("events.raffle.no_number")}</p>}
        {won.length > 0 && <p role="status" className="flex items-center gap-2 rounded-lg bg-success-soft p-3 text-sm font-semibold text-success">
          <PartyPopper aria-hidden="true" className="h-5 w-5" />{t("events.raffle.you_won", { number: raffle.my_number ?? "" })}
          {won.some((w) => w.prize) && ` ${won.map((w) => w.prize).filter(Boolean).join(", ")}`}
        </p>}

        {failed && <ErrorNote>{failed}</ErrorNote>}

        {raffle.can_draw && <div className="space-y-3 rounded-lg border border-line bg-surface-2 p-3">
          <p className="text-xs text-muted tabular-nums">{t("events.raffle.in_play", { count: raffle.in_play })}</p>
          <form onSubmit={draw} className="flex flex-wrap items-end gap-2">
            <label className="min-w-0 flex-1 space-y-1">
              <span className="text-xs font-semibold text-muted">{t("events.raffle.prize")} <span className="font-normal">({t("events.raffle.prize_hint")})</span></span>
              <input maxLength={200} value={prize} onChange={(e) => setPrize(e.target.value)} className={`${fieldClass} w-full min-h-11`} />
            </label>
            <button disabled={busy || raffle.in_play === 0} aria-busy={busy || undefined}
              className="inline-flex min-h-14 items-center gap-2 rounded-xl bg-accent px-6 text-lg font-bold text-on-accent disabled:opacity-50">
              <Dices aria-hidden="true" className="h-5 w-5" />{t("events.raffle.draw")}
            </button>
          </form>
          {raffle.in_play === 0 && <p className="text-sm text-muted">{t("events.raffle.empty_drum")}</p>}
        </div>}

        {latest && <div className="rounded-xl border border-line p-4 text-center">
          <p className="text-xs font-semibold text-muted">{t("events.raffle.latest")}</p>
          <p className="text-6xl font-black text-accent tabular-nums" aria-live="polite">{latest.number}</p>
          {latest.prize && <p className="mt-1 text-sm font-semibold text-foreground">{latest.prize}</p>}
          {latest.name && <p className="text-sm text-muted">{latest.name}</p>}
          {raffle.can_draw && <button type="button" onClick={() => setBig(true)} className="mt-3 inline-flex min-h-11 items-center gap-2 rounded-lg border border-line px-4 text-sm font-medium">
            <Maximize2 aria-hidden="true" className="h-4 w-4" />{t("events.raffle.big")}
          </button>}
        </div>}

        <div>
          <h3 className="mb-2 text-xs font-semibold text-muted">{t("events.raffle.drawn")}</h3>
          {draws.length === 0 ? <p className="text-sm text-muted">{t("events.raffle.none_yet")}</p> : (
            <ul className="divide-y divide-line rounded-lg border border-line">
              {draws.map((d) => <DrawRow key={`${d.number}-${d.drawn_at}`} draw={d} mine={d.number === raffle.my_number} />)}
            </ul>
          )}
        </div>
      </section>
      {big && latest && <BigNumber draw={latest} onClose={() => setBig(false)} />}
    </Panel>
  );
}

function DrawRow({ draw, mine }: { draw: RaffleDraw; mine: boolean }) {
  const { t } = useI18n();
  return (
    <li className={`flex flex-wrap items-center gap-3 px-3 py-2 text-sm ${mine ? "bg-success-soft" : ""}`}>
      <strong className={`w-16 text-lg tabular-nums ${mine ? "text-success" : "text-foreground"}`}>{draw.number}</strong>
      <span className="min-w-0 flex-1">
        {draw.prize && <span className="block font-medium text-foreground break-words">{draw.prize}</span>}
        {draw.name && <span className="block text-xs text-muted">{draw.name}</span>}
        {mine && <span className="block text-xs font-semibold text-success">{t("events.raffle.yours")}</span>}
      </span>
      <span className="text-xs text-muted tabular-nums">{formatMoment(draw.drawn_at).slice(11)}</span>
    </li>
  );
}

/** The latest number as large as the screen allows, for a projector. */
function BigNumber({ draw, onClose }: { draw: RaffleDraw; onClose: () => void }) {
  const { t } = useI18n();
  const panel = useRef<HTMLDivElement>(null);
  const onKeyDown = useDialogFocus(panel, { onEscape: onClose });
  return (
    <div ref={panel} role="dialog" aria-modal="true" aria-label={t("events.raffle.latest")} tabIndex={-1} onKeyDown={onKeyDown}
      className="fixed inset-0 z-50 flex flex-col items-center justify-center gap-6 bg-white p-6 text-center text-black">
      <button type="button" onClick={onClose} aria-label={t("base.action.close")} className="absolute right-4 top-4 grid h-11 w-11 place-items-center rounded-md border border-black/20">
        <X aria-hidden="true" className="h-5 w-5" />
      </button>
      <p className="text-2xl font-semibold">{t("events.raffle.latest")}</p>
      <p className="font-black leading-none tabular-nums" style={{ fontSize: "min(40vw, 55vh)" }}>{draw.number}</p>
      {draw.prize && <p className="text-4xl font-semibold">{draw.prize}</p>}
      {draw.name && <p className="text-3xl">{draw.name}</p>}
    </div>
  );
}
