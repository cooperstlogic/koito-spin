// The server computes calendar ranges (a year, month or ISO week) in the
// zone this cookie names, so keep it in step with the browser: rewrite it
// whenever the browser's zone has changed (travel, a moved machine).
export function initTimezoneCookie() {
  if (typeof window === "undefined") return;

  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
  if (!tz) return;

  const current = document.cookie
    .split("; ")
    .find((c) => c.startsWith("tz="))
    ?.slice(3);
  if (current === tz) return;

  document.cookie = `tz=${tz}; Path=/; Max-Age=31536000; SameSite=Lax`;
}
