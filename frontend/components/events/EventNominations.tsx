"use client";

/**
 * Номинаци (events 1.9.0). An attendee whose check-in is confirmed votes once
 * per open nomination — a tap on a nominee, confirmed, and final. A closed
 * nomination shows its tally and winner. An organiser adds and edits
 * nominations, moves them between draft, open and closed, and watches the
 * counts, read again every ten seconds while the tab is visible.
 */

import { useCallback, useEffect, useState } from "react";
import { Award, Check, Pencil, Plus, Trash2, Trophy, UserRound } from "lucide-react";

import { extrasApi, type Nomination, type NominationInput, type NominationStatus, type Nominee } from "@/lib/api/events";
import { useI18n } from "@/lib/i18n";
import { useErrorMessage } from "@/lib/useErrorMessage";
import { isHttpsUrl, leaders } from "@/lib/eventExtras";
import { Chip, ErrorNote, Panel } from "@/components/module/kit";
import { Banner, LoadingBlock, useConfirm } from "@/components/ui";
import NominationForm from "./NominationForm";

const REFRESH_EVERY = 10_000;
const statusTone: Record<NominationStatus, "slate" | "blue" | "emerald"> = { draft: "slate", open: "blue", closed: "emerald" };

type Data = { nominations: Nomination[]; can_manage: boolean; can_vote: boolean };

export default function EventNominations({ eventID }: { eventID: string }) {
  const { t } = useI18n();
  const errorMessage = useErrorMessage();
  const confirm = useConfirm();
  const [data, setData] = useState<Data | null>(null);
  const [failed, setFailed] = useState("");
  const [busy, setBusy] = useState(false);
  const [editing, setEditing] = useState<Nomination | "new" | null>(null);
  const [kept, setKept] = useState(false);

  const load = useCallback(async () => {
    try {
      const r = await extrasApi.nominations(eventID);
      setData({ nominations: r.nominations ?? [], can_manage: !!r.can_manage, can_vote: !!r.can_vote });
      setFailed("");
    } catch (err) { setFailed(errorMessage(err)); }
  }, [eventID, errorMessage]);

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => { if (document.visibilityState === "visible") void load(); }, REFRESH_EVERY);
    return () => window.clearInterval(timer);
  }, [load]);

  async function act(run: () => Promise<unknown>) {
    setBusy(true); setFailed("");
    try { await run(); await load(); }
    catch (err) { setFailed(errorMessage(err)); }
    finally { setBusy(false); }
  }

  async function save(input: NominationInput) {
    const target = editing;
    await act(async () => {
      if (target && target !== "new") {
        const r = await extrasApi.updateNomination(eventID, target.id, input);
        const asked = JSON.stringify(input.nominees);
        const had = JSON.stringify(target.nominees.map((n) => ({ name: n.name, description: n.description, photo_url: n.photo_url })));
        setKept(!r.nominees_replaced && asked !== had);
      } else {
        await extrasApi.createNomination(eventID, input);
        setKept(false);
      }
      setEditing(null);
    });
  }

  function setStatus(n: Nomination, status: NominationStatus) {
    const input: NominationInput = {
      title: n.title, description: n.description, position: n.position, status,
      nominees: n.nominees.map((x) => ({ name: x.name, description: x.description, photo_url: x.photo_url })),
    };
    void act(() => extrasApi.updateNomination(eventID, n.id, input));
  }

  async function remove(n: Nomination) {
    if (!(await confirm({ title: t("events.nominations.delete_confirm", { title: n.title }), confirmLabel: t("events.nominations.delete"), tone: "danger" }))) return;
    await act(() => extrasApi.deleteNomination(eventID, n.id));
  }

  async function vote(n: Nomination, nominee: Nominee) {
    if (!(await confirm({ title: t("events.nominations.vote_confirm", { name: nominee.name }), body: t("events.nominations.vote_body"), confirmLabel: t("events.nominations.vote") }))) return;
    await act(() => extrasApi.vote(eventID, n.id, nominee.id));
  }

  if (!data) return failed ? <ErrorNote>{failed}</ErrorNote> : <LoadingBlock rows={1} />;
  const manager = data.can_manage;
  const shown = manager ? data.nominations : data.nominations.filter((n) => n.status !== "draft");
  if (!manager && shown.length === 0) return null;

  const btn = "inline-flex min-h-11 items-center gap-1.5 rounded-lg border border-line px-3 text-xs font-semibold text-muted hover:text-foreground disabled:opacity-50";
  const nextPosition = Math.max(0, ...data.nominations.map((n) => n.position)) + 1;
  return (
    <Panel>
      <section id="nominations" aria-labelledby="nominations-title" className="scroll-mt-24">
        <header className="flex flex-wrap items-start justify-between gap-3 border-b border-line px-4 py-3">
          <div className="min-w-0">
            <h2 id="nominations-title" className="flex items-center gap-2 text-sm font-semibold text-foreground"><Award aria-hidden="true" className="h-4 w-4" />{t("events.nominations.title")}</h2>
            <p className="mt-1 text-xs text-muted">{t("events.nominations.hint")}</p>
          </div>
          {manager && !editing && <button type="button" disabled={busy} onClick={() => { setEditing("new"); setKept(false); }} className={btn}><Plus aria-hidden="true" className="h-3.5 w-3.5" />{t("events.nominations.new")}</button>}
        </header>

        <div className="space-y-4 p-4">
          {failed && <ErrorNote>{failed}</ErrorNote>}
          {kept && <Banner tone="warning" message={t("events.nominations.kept")} onDismiss={() => setKept(false)} />}
          {!manager && !data.can_vote && shown.some((n) => n.status === "open") && <p className="rounded-md bg-surface-2 p-3 text-sm text-muted">{t("events.nominations.cannot_vote")}</p>}
          {editing === "new" && <NominationForm position={nextPosition} busy={busy} onSave={save} onCancel={() => setEditing(null)} />}
          {manager && shown.length === 0 && editing !== "new" && <p className="py-4 text-center text-sm text-muted">{t("events.nominations.empty")}</p>}

          {shown.map((n) => editing !== "new" && editing?.id === n.id
            ? <NominationForm key={n.id} initial={n} position={n.position} busy={busy} onSave={save} onCancel={() => setEditing(null)} />
            : <NominationCard key={n.id} nomination={n} manager={manager} canVote={data.can_vote} busy={busy}
                onVote={(x) => void vote(n, x)} onStatus={(s) => setStatus(n, s)} onEdit={() => { setEditing(n); setKept(false); }} onDelete={() => void remove(n)} />)}
        </div>
      </section>
    </Panel>
  );
}

function NominationCard({ nomination: n, manager, canVote, busy, onVote, onStatus, onEdit, onDelete }: {
  nomination: Nomination; manager: boolean; canVote: boolean; busy: boolean;
  onVote: (nominee: Nominee) => void; onStatus: (status: NominationStatus) => void; onEdit: () => void; onDelete: () => void;
}) {
  const { t } = useI18n();
  const top = leaders(n.nominees);
  const total = n.nominees.reduce((sum, x) => sum + (x.votes ?? 0), 0);
  const counted = n.nominees.some((x) => typeof x.votes === "number");
  const votable = n.status === "open" && canVote && !n.my_vote;
  const btn = "inline-flex min-h-11 items-center gap-1.5 rounded-lg border border-line px-3 text-xs font-semibold text-muted hover:text-foreground disabled:opacity-50";

  return (
    <article className="space-y-3 rounded-lg border border-line p-3 sm:p-4">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0">
          <h3 className="font-semibold text-foreground break-words">{n.title}</h3>
          {n.description && <p className="mt-1 whitespace-pre-wrap text-sm text-muted">{n.description}</p>}
        </div>
        <span className="flex flex-wrap items-center gap-2">
          <Chip tone={statusTone[n.status]}>{t(`events.nominations.status.${n.status}`)}</Chip>
          {counted && <span className="text-xs text-muted tabular-nums">{t("events.nominations.total", { count: total })}</span>}
        </span>
      </div>

      <ul className="grid gap-2 sm:grid-cols-2">
        {n.nominees.map((x) => {
          const mine = n.my_vote === x.id;
          const winner = n.status === "closed" && top.has(x.id);
          const body = <>
            {x.photo_url && isHttpsUrl(x.photo_url)
              // eslint-disable-next-line @next/next/no-img-element -- organiser-given links on any host
              ? <img src={x.photo_url} alt="" loading="lazy" className="h-16 w-16 shrink-0 rounded-lg object-cover bg-surface-2" />
              : <span aria-hidden="true" className="grid h-16 w-16 shrink-0 place-items-center rounded-lg bg-surface-2 text-subtle"><UserRound className="h-7 w-7" /></span>}
            <span className="min-w-0 flex-1">
              <strong className="block text-sm text-foreground break-words">{x.name}</strong>
              {x.description && <span className="mt-0.5 block text-xs text-muted break-words">{x.description}</span>}
              <span className="mt-1 flex flex-wrap gap-1.5">
                {mine && <Chip tone="blue"><Check aria-hidden="true" className="mr-0.5 inline h-3 w-3" />{t("events.nominations.my_vote")}</Chip>}
                {winner && <Chip tone="emerald"><Trophy aria-hidden="true" className="mr-0.5 inline h-3 w-3" />{t("events.nominations.winner")}</Chip>}
                {typeof x.votes === "number" && <span className="text-xs font-semibold text-foreground tabular-nums">{t("events.nominations.votes", { count: x.votes })}</span>}
              </span>
            </span>
          </>;
          const frame = `flex w-full items-center gap-3 rounded-lg border p-2 text-left ${mine ? "border-accent bg-accent-soft" : winner ? "border-success bg-success-soft" : "border-line"}`;
          return <li key={x.id}>
            {votable
              ? <button type="button" disabled={busy} onClick={() => onVote(x)} aria-label={`${t("events.nominations.vote")}: ${x.name}`}
                  className={`${frame} min-h-11 hover:border-accent disabled:opacity-50`}>{body}</button>
              : <div className={frame}>{body}</div>}
          </li>;
        })}
      </ul>

      {manager && <div className="flex flex-wrap items-center gap-2">
        <span role="group" aria-label={t("events.nominations.set_label")} className="flex flex-wrap gap-1">
          {(["draft", "open", "closed"] as NominationStatus[]).map((s) => (
            <button key={s} type="button" disabled={busy || n.status === s} aria-pressed={n.status === s} onClick={() => onStatus(s)}
              className={`${btn} ${n.status === s ? "border-accent text-accent" : ""}`}>{t(`events.nominations.set.${s}`)}</button>
          ))}
        </span>
        <button type="button" disabled={busy} onClick={onEdit} className={btn}><Pencil aria-hidden="true" className="h-3.5 w-3.5" />{t("events.nominations.edit")}</button>
        {total === 0 && <button type="button" disabled={busy} onClick={onDelete} className={`${btn} ml-auto`}><Trash2 aria-hidden="true" className="h-3.5 w-3.5" />{t("events.nominations.delete")}</button>}
      </div>}
    </article>
  );
}
