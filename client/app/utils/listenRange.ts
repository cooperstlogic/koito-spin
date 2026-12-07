// Date ranges for chart pages, in the browser's local time.
//
// The Last Played page uses calendar periods: DAY is a calendar day
// (from/to in unix seconds), WEEK an ISO week (year + week, Monday to
// Sunday, as the server computes it), MONTH a calendar month and YEAR a
// calendar year, and each can be stepped back and forward. The top charts
// keep Koito's rolling periods (the past 24 hours, 7 days and so on).

export type RangeMode =
  | "day"
  | "week"
  | "month"
  | "year"
  | "all_time"
  | "custom";

export const TIMEFRAME_KEYS = [
  "period",
  "year",
  "month",
  "week",
  "from",
  "to",
] as const;

export function hasTimeframe(p: URLSearchParams): boolean {
  return TIMEFRAME_KEYS.some((k) => p.get(k));
}

const DAY_MS = 24 * 60 * 60 * 1000;

export function startOfDay(d: Date): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate());
}

function addDays(d: Date, n: number): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
}

const toUnix = (d: Date) => Math.floor(d.getTime() / 1000);

// ISO 8601 week of a date: weeks start on Monday, and week 1 is the week
// with the year's first Thursday (the one containing January 4).
export function isoWeek(d: Date): { year: number; week: number } {
  const day = (d.getDay() + 6) % 7; // Monday = 0
  const thursday = addDays(startOfDay(d), 3 - day);
  const year = thursday.getFullYear();
  const jan1 = new Date(year, 0, 1);
  const week =
    1 + Math.floor(Math.round((thursday.getTime() - jan1.getTime()) / DAY_MS) / 7);
  return { year, week };
}

// 52 or 53: December 28 is always in the year's last ISO week.
export function isoWeeksInYear(year: number): number {
  return isoWeek(new Date(year, 11, 28)).week;
}

export function isoWeekStart(year: number, week: number): Date {
  const jan4 = new Date(year, 0, 4);
  const monday = addDays(jan4, -((jan4.getDay() + 6) % 7));
  return addDays(monday, (week - 1) * 7);
}

// How many months of a calendar year have started by `now` (0 for a future
// year).
export function monthsAvailable(year: number, now = new Date()): number {
  if (year < now.getFullYear()) return 12;
  if (year > now.getFullYear()) return 0;
  return now.getMonth() + 1;
}

// How many ISO weeks of an ISO week-year have started by `now`. Near New
// Year the ISO year can differ from the calendar year: Dec 29-31 can be in
// week 1 of the next year, and Jan 1-3 in the last week of the previous one.
export function weeksAvailable(year: number, now = new Date()): number {
  const current = isoWeek(now);
  if (year < current.year) return isoWeeksInYear(year);
  if (year > current.year) return 0;
  return current.week;
}

// The latest year with a started month or ISO week.
export function latestYear(now = new Date()): number {
  return Math.max(now.getFullYear(), isoWeek(now).year);
}

// A month or week with no year means the most recent one, as the server
// reads it: this year, or last year when that month or week hasn't come yet.
export function withDefaultYear(
  p: URLSearchParams,
  now = new Date(),
): URLSearchParams {
  if (p.get("year") || p.get("from")) return p;
  const month = int(p.get("month"));
  const week = int(p.get("week"));
  let year: number;
  if (!isNaN(month)) {
    year = now.getFullYear() - (now.getMonth() + 1 < month ? 1 : 0);
  } else if (!isNaN(week)) {
    year = now.getFullYear() - (isoWeek(now).week < week ? 1 : 0);
  } else {
    return p;
  }
  return paramsWith(p, { year: String(year) });
}

const int = (v: string | null) => (v ? parseInt(v, 10) : NaN);

// Which calendar period the URL selects. A from/to range that covers exactly
// one local day (as the activity grid's day links set it) counts as a day.
export function modeFromParams(p: URLSearchParams): RangeMode {
  const from = int(p.get("from"));
  if (!isNaN(from)) {
    const to = int(p.get("to"));
    const start = new Date(from * 1000);
    if (
      !isNaN(to) &&
      startOfDay(start).getTime() === start.getTime() &&
      to === toUnix(addDays(start, 1)) - 1
    ) {
      return "day";
    }
    return "custom";
  }
  const year = int(p.get("year"));
  if (!isNaN(year)) {
    if (p.get("month")) return "month";
    if (p.get("week")) return "week";
    return "year";
  }
  return "all_time";
}

export function rangeFromParams(
  p: URLSearchParams,
  now = new Date(),
): { from: Date; to: Date } | null {
  const mode = modeFromParams(p);
  const year = int(p.get("year"));
  switch (mode) {
    case "day":
    case "custom": {
      const from = new Date(int(p.get("from")) * 1000);
      const to = p.get("to") ? new Date(int(p.get("to")) * 1000) : now;
      return { from, to };
    }
    case "week": {
      const from = isoWeekStart(year, int(p.get("week")));
      return { from, to: new Date(addDays(from, 7).getTime() - 1000) };
    }
    case "month": {
      const from = new Date(year, int(p.get("month")) - 1, 1);
      return { from, to: new Date(new Date(year, int(p.get("month")), 1).getTime() - 1000) };
    }
    case "year":
      return {
        from: new Date(year, 0, 1),
        to: new Date(new Date(year + 1, 0, 1).getTime() - 1000),
      };
    default:
      return null;
  }
}

// The URL parameters for a calendar period: the one containing `at`.
export function calendarParams(
  mode: RangeMode,
  at = new Date(),
): Record<string, string | null> {
  const clear = { period: null, year: null, month: null, week: null, from: null, to: null };
  switch (mode) {
    case "day": {
      const from = startOfDay(at);
      return {
        ...clear,
        from: String(toUnix(from)),
        to: String(toUnix(addDays(from, 1)) - 1),
      };
    }
    case "week": {
      const { year, week } = isoWeek(at);
      return { ...clear, year: String(year), week: String(week) };
    }
    case "month":
      return {
        ...clear,
        year: String(at.getFullYear()),
        month: String(at.getMonth() + 1),
      };
    case "year":
      return { ...clear, year: String(at.getFullYear()) };
    default:
      return { ...clear, period: "all_time" };
  }
}

// The parameters for the period before (-1) or after (+1) the one selected,
// or null when the selection can't be stepped (all time, a custom range) or
// the step would start in the future.
export function stepParams(
  p: URLSearchParams,
  dir: -1 | 1,
  now = new Date(),
): Record<string, string | null> | null {
  const mode = modeFromParams(p);
  const range = rangeFromParams(p, now);
  if (!range || mode === "custom" || mode === "all_time") return null;
  let at: Date;
  switch (mode) {
    case "day":
      at = addDays(range.from, dir);
      break;
    case "week":
      at = addDays(range.from, 7 * dir);
      break;
    case "month":
      at = new Date(range.from.getFullYear(), range.from.getMonth() + dir, 1);
      break;
    case "year":
      at = new Date(range.from.getFullYear() + dir, 0, 1);
      break;
  }
  const next = calendarParams(mode, at);
  const nextRange = rangeFromParams(paramsWith(p, next), now)!;
  if (nextRange.from > now) return null;
  return next;
}

export function paramsWith(
  p: URLSearchParams,
  changes: Record<string, string | null>,
): URLSearchParams {
  const next = new URLSearchParams(p);
  for (const [k, v] of Object.entries(changes)) {
    if (v === null) next.delete(k);
    else next.set(k, v);
  }
  return next;
}

// Old /listens links (and the top charts' tabs) use rolling periods; on the
// Last Played page they mean the calendar period containing today.
export function calendarFromPeriod(
  p: URLSearchParams,
  now = new Date(),
): URLSearchParams | null {
  const period = p.get("period");
  if (period === "day" || period === "week" || period === "month" || period === "year") {
    return paramsWith(p, calendarParams(period, now));
  }
  return null;
}

export function formatRange(p: URLSearchParams, now = new Date()): string {
  const mode = modeFromParams(p);
  const range = rangeFromParams(p, now);
  if (!range) return "All time";
  const long = (d: Date, opts: Intl.DateTimeFormatOptions) =>
    new Intl.DateTimeFormat(undefined, opts).format(d);
  switch (mode) {
    case "day":
      return long(range.from, {
        weekday: "long",
        year: "numeric",
        month: "long",
        day: "numeric",
      });
    case "week":
      return `Week ${p.get("week")}, ${long(range.from, {
        // Show the start's year when the week spans New Year.
        year:
          range.from.getFullYear() === range.to.getFullYear()
            ? undefined
            : "numeric",
        month: "long",
        day: "numeric",
      })} – ${long(range.to, { year: "numeric", month: "long", day: "numeric" })}`;
    case "month":
      return long(range.from, { year: "numeric", month: "long" });
    case "year":
      return String(range.from.getFullYear());
    default: {
      const opts: Intl.DateTimeFormatOptions = {
        year: "numeric",
        month: "long",
        day: "numeric",
      };
      return `${long(range.from, opts)} – ${long(range.to, opts)}`;
    }
  }
}
