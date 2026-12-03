import { describe, expect, it } from "vitest";
import {
  addAgendaRow, buildExtras, cleanAgenda, cleanNominees, isHttpsUrl, isSafeAppLink, latestDraw, leaders,
  moveAgendaRow, myWins, parseOptionalWhole, removeAgendaRow, updateAgendaRow,
} from "@/lib/eventExtras";
import { errorText } from "@/lib/errorMessage";
import type { AgendaItem, Nominee, RaffleDraw } from "@/lib/api/events";

const row = (title: string, time = "", note = ""): AgendaItem => ({ time, title, note });
const form = (patch: Partial<Parameters<typeof buildExtras>[0]> = {}) =>
  ({ agenda: [], photosUrl: "", ticketPrice: "", raffleFrom: "", raffleTo: "", ...patch });

describe("agenda rows", () => {
  it("adds, edits, removes and moves rows without touching the others", () => {
    let rows = addAgendaRow([row("A"), row("B")]);
    expect(rows).toHaveLength(3);
    rows = updateAgendaRow(rows, 2, { title: "C", time: "19:00" });
    expect(rows[2]).toEqual(row("C", "19:00"));
    expect(moveAgendaRow(rows, 2, -1).map((r) => r.title)).toEqual(["A", "C", "B"]);
    expect(moveAgendaRow(rows, 0, 1).map((r) => r.title)).toEqual(["B", "A", "C"]);
    expect(removeAgendaRow(rows, 1).map((r) => r.title)).toEqual(["A", "C"]);
  });

  it("leaves the list as it is when a move runs past either end", () => {
    const rows = [row("A"), row("B")];
    expect(moveAgendaRow(rows, 0, -1)).toBe(rows);
    expect(moveAgendaRow(rows, 1, 1)).toBe(rows);
  });

  it("trims and drops wholly blank rows", () => {
    expect(cleanAgenda([row(" A ", " 18:00 "), row(""), row("", "", "  ")])).toEqual([row("A", "18:00")]);
  });
});

describe("extras form", () => {
  it("sends blanks as no ticket and no raffle", () => {
    expect(buildExtras(form())).toEqual({ problem: null, input: { agenda: [], photos_url: "", ticket_price: 0, raffle_from: null, raffle_to: null } });
  });

  it("refuses what the server would", () => {
    expect(buildExtras(form({ agenda: [row("", "18:00")] })).problem).toBe("agenda_title");
    expect(buildExtras(form({ photosUrl: "http://photos.example" })).problem).toBe("photos_url");
    expect(buildExtras(form({ ticketPrice: "12.5" })).problem).toBe("ticket_price");
    expect(buildExtras(form({ raffleFrom: "200" })).problem).toBe("raffle_range");
    expect(buildExtras(form({ raffleFrom: "250", raffleTo: "200" })).problem).toBe("raffle_range");
    expect(buildExtras(form({ raffleFrom: "0", raffleTo: "10000" })).problem).toBe("raffle_range");
  });

  it("builds the body for a ticketed raffle", () => {
    const built = buildExtras(form({ agenda: [row("Нээлт", "18:00")], photosUrl: " https://photos.example/a ", ticketPrice: "25000", raffleFrom: "200", raffleTo: "250" }));
    expect(built.input).toEqual({ agenda: [row("Нээлт", "18:00")], photos_url: "https://photos.example/a", ticket_price: 25000, raffle_from: 200, raffle_to: 250 });
  });

  it("reads whole numbers only", () => {
    expect(parseOptionalWhole(" ")).toBeNull();
    expect(parseOptionalWhole("07")).toBe(7);
    expect(parseOptionalWhole("-1")).toBeNaN();
  });
});

describe("links", () => {
  it("accepts only https album and photo links", () => {
    expect(isHttpsUrl("https://photos.app.goo.gl/x")).toBe(true);
    expect(isHttpsUrl("javascript:alert(1)")).toBe(false);
    expect(isHttpsUrl("photos.example")).toBe(false);
  });

  it("follows bank app links but never script or data ones", () => {
    expect(isSafeAppLink("khanbank://q?qPay_QRcode=abc")).toBe(true);
    expect(isSafeAppLink("https://qpay.mn/q/abc")).toBe(true);
    expect(isSafeAppLink(" JavaScript:alert(1)")).toBe(false);
    expect(isSafeAppLink("data:text/html,x")).toBe(false);
    expect(isSafeAppLink("no-scheme")).toBe(false);
  });
});

describe("raffle", () => {
  const draws: RaffleDraw[] = [
    { number: 214, prize: "Чихэвч", drawn_at: "2026-12-06T12:10:00Z" },
    { number: 230, prize: "", drawn_at: "2026-12-06T12:20:00Z" },
    { number: 214, prize: "Ном", drawn_at: "2026-12-06T12:00:00Z" },
  ];

  it("marks the caller's number among the draws", () => {
    expect(myWins(draws, 214).map((d) => d.prize)).toEqual(["Чихэвч", "Ном"]);
    expect(myWins(draws, 201)).toEqual([]);
    expect(myWins(draws, null)).toEqual([]);
  });

  it("finds the latest draw whatever the order", () => {
    expect(latestDraw(draws)?.number).toBe(230);
    expect(latestDraw([])).toBeNull();
  });
});

describe("nominations", () => {
  const nominee = (id: string, votes?: number): Nominee => ({ id, name: id, description: "", photo_url: "", votes });

  it("names every nominee tied at the top as a winner", () => {
    expect([...leaders([nominee("a", 3), nominee("b", 5), nominee("c", 5)])]).toEqual(["b", "c"]);
  });

  it("names no winner without counts or votes", () => {
    expect(leaders([nominee("a"), nominee("b")]).size).toBe(0);
    expect(leaders([nominee("a", 0), nominee("b", 0)]).size).toBe(0);
  });

  it("drops blank nominee rows and flags one without a name", () => {
    expect(cleanNominees([{ name: " A ", description: "", photo_url: "" }, { name: "", description: "", photo_url: "" }]))
      .toEqual({ nominees: [{ name: "A", description: "", photo_url: "" }], nameless: false });
    expect(cleanNominees([{ name: "", description: "x", photo_url: "" }]).nameless).toBe(true);
  });
});

describe("extras errors", () => {
  const t = (key: string) => key;
  it("maps the API's sentences to the reader's language", () => {
    expect(errorText({ status: 409, message: "raffle numbers have been given out; the range can only grow around them" }, t)).toBe("base.error.raffle_range_grow");
    expect(errorText({ status: 502, message: "QPay could not create the invoice; try again" }, t)).toBe("base.error.qpay_invoice");
    expect(errorText({ status: 403, message: "only those whose attendance is confirmed may vote" }, t)).toBe("base.error.nomination_vote_attended");
    expect(errorText({ status: 400, message: "the raffle range must be 0–999999, ascending, at most 10000 numbers" }, t)).toBe("base.error.raffle_range");
  });
});
