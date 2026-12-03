/**
 * Pure rules behind an event's extras (events 1.9.0): the organiser's agenda
 * rows, the settings form's checks, the raffle's "did I win" and the
 * nominations' winner. Kept apart from the components so they can be tested
 * without a DOM.
 */

import type { AgendaItem, ExtrasInput, Nominee, RaffleDraw } from "@/lib/api/events";

export const blankAgendaItem: AgendaItem = { time: "", title: "", note: "" };

export function addAgendaRow(rows: AgendaItem[]): AgendaItem[] {
  return [...rows, { ...blankAgendaItem }];
}

export function removeAgendaRow(rows: AgendaItem[], index: number): AgendaItem[] {
  return rows.filter((_, i) => i !== index);
}

export function updateAgendaRow(rows: AgendaItem[], index: number, patch: Partial<AgendaItem>): AgendaItem[] {
  return rows.map((row, i) => (i === index ? { ...row, ...patch } : row));
}

/** Swaps a row with its neighbour; a move past either end changes nothing. */
export function moveAgendaRow(rows: AgendaItem[], index: number, by: -1 | 1): AgendaItem[] {
  const to = index + by;
  if (index < 0 || index >= rows.length || to < 0 || to >= rows.length) return rows;
  const next = [...rows];
  [next[index], next[to]] = [next[to], next[index]];
  return next;
}

/** Trimmed, with wholly blank rows dropped — an empty row left at the end is not an error. */
export function cleanAgenda(rows: AgendaItem[]): AgendaItem[] {
  return rows
    .map((row) => ({ time: row.time.trim(), title: row.title.trim(), note: row.note.trim() }))
    .filter((row) => row.time || row.title || row.note);
}

/** "" → null; anything else that is not a whole number ≥ 0 → NaN, for the form to refuse. */
export function parseOptionalWhole(value: string): number | null {
  const v = value.trim();
  if (!v) return null;
  return /^\d+$/.test(v) ? Number(v) : NaN;
}

export function isHttpsUrl(value: string): boolean {
  try {
    const url = new URL(value);
    return url.protocol === "https:" && !!url.hostname;
  } catch {
    return false;
  }
}

/** A bank app link from QPay is followed only if it is not script or data. */
export function isSafeAppLink(value: string): boolean {
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(value.trim())?.[1]?.toLowerCase();
  return !!scheme && !["javascript", "data", "vbscript", "file", "blob"].includes(scheme);
}

export type ExtrasProblem = "agenda_title" | "photos_url" | "ticket_price" | "raffle_range" | null;

/** What the settings form would send, or the first thing wrong with it. The server checks again. */
export function buildExtras(form: {
  agenda: AgendaItem[]; photosUrl: string; ticketPrice: string; raffleFrom: string; raffleTo: string;
}): { input: ExtrasInput; problem: null } | { input: null; problem: Exclude<ExtrasProblem, null> } {
  const agenda = cleanAgenda(form.agenda);
  if (agenda.some((row) => !row.title)) return { input: null, problem: "agenda_title" };
  const photos = form.photosUrl.trim();
  if (photos && !isHttpsUrl(photos)) return { input: null, problem: "photos_url" };
  const price = parseOptionalWhole(form.ticketPrice) ?? 0;
  if (Number.isNaN(price)) return { input: null, problem: "ticket_price" };
  const from = parseOptionalWhole(form.raffleFrom);
  const to = parseOptionalWhole(form.raffleTo);
  if ((from === null) !== (to === null)) return { input: null, problem: "raffle_range" };
  if (from !== null && to !== null && (Number.isNaN(from) || Number.isNaN(to) || from > to || to > 999999 || to - from + 1 > 10000)) {
    return { input: null, problem: "raffle_range" };
  }
  return { input: { agenda, photos_url: photos, ticket_price: price, raffle_from: from, raffle_to: to }, problem: null };
}

/** The draws the caller's number won, newest first as the server lists them. */
export function myWins(draws: RaffleDraw[], myNumber: number | null | undefined): RaffleDraw[] {
  if (myNumber === null || myNumber === undefined) return [];
  return draws.filter((d) => d.number === myNumber);
}

/** The most recent draw, by drawn_at, whatever order the list came in. */
export function latestDraw(draws: RaffleDraw[]): RaffleDraw | null {
  let latest: RaffleDraw | null = null;
  for (const d of draws) if (!latest || Date.parse(d.drawn_at) > Date.parse(latest.drawn_at)) latest = d;
  return latest;
}

/** The nominees with the most votes (ties all win); none when no counts are shown or nobody voted. */
export function leaders(nominees: Nominee[]): Set<string> {
  const counted = nominees.filter((n) => typeof n.votes === "number");
  const top = Math.max(0, ...counted.map((n) => n.votes ?? 0));
  if (top === 0) return new Set();
  return new Set(counted.filter((n) => n.votes === top).map((n) => n.id));
}

export type NomineeRow = { name: string; description: string; photo_url: string };

/** Trimmed, blank rows dropped; a row with a description or photo but no name is a problem. */
export function cleanNominees(rows: NomineeRow[]): { nominees: NomineeRow[]; nameless: boolean } {
  const nominees = rows
    .map((r) => ({ name: r.name.trim(), description: r.description.trim(), photo_url: r.photo_url.trim() }))
    .filter((r) => r.name || r.description || r.photo_url);
  return { nominees, nameless: nominees.some((r) => !r.name) };
}
