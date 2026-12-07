import { useLocation, useNavigate } from "react-router";
import { useEffect, useState } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { average } from "color.js";
import { type PaginatedResponse } from "api/api";
import PeriodSelector from "~/components/PeriodSelector";
import { useAppContext } from "~/providers/AppProvider";
import { siteTitle } from "~/branding";
import {
  calendarParams,
  formatRange,
  hasTimeframe,
  latestYear,
  modeFromParams,
  monthsAvailable,
  paramsWith,
  rangeFromParams,
  stepParams,
  weeksAvailable,
  withDefaultYear,
  type RangeMode,
} from "~/utils/listenRange";

interface ChartLayoutProps<T> {
  title: "Top Albums" | "Top Tracks" | "Top Artists" | "Last Played";
  initialData: PaginatedResponse<T>;
  endpoint: string;
  // Calendar periods (a day, an ISO week, a month, a year) that can be
  // stepped back and forward, instead of the rolling periods of the charts.
  calendar?: boolean;
  render: (opts: {
    data: PaginatedResponse<T>;
    page: number;
    onNext: () => void;
    onPrev: () => void;
    onFirst: () => void;
  }) => React.ReactNode;
}

// The API query for a chart page: the page's own parameters, with a default
// period when the URL has none (the API returns nothing without one).
export function chartApiParams(
  request: Request,
  defaultPeriod: "day" | "all_time",
): URLSearchParams {
  const params = new URL(request.url).searchParams;
  if (!hasTimeframe(params)) params.set("period", defaultPeriod);
  if (!params.get("page")) params.set("page", "1");
  return params;
}

export default function ChartLayout<T>({
  title,
  initialData,
  endpoint,
  calendar = false,
  render,
}: ChartLayoutProps<T>) {
  const pgTitle = `${title} - ${siteTitle}`;

  const location = useLocation();
  const navigate = useNavigate();

  const { firstActivity } = useAppContext();

  const now = new Date();
  // A month or week with no year (an old link) gets the year the server
  // reads it as, so the dropdowns and the date line match the data.
  const currentParams = withDefaultYear(
    new URLSearchParams(location.search),
    now,
  );
  const currentPage = Math.max(
    1,
    parseInt(currentParams.get("page") || "1", 10) || 1,
  );

  // The route's loader runs on every navigation, so its data is current.
  const data = initialData;

  const [bgColor, setBgColor] = useState<string>("(--color-bg)");

  useEffect(() => {
    if ((data?.items?.length ?? 0) === 0) return;

    const img = (data.items[0] as any)?.item?.image;
    if (!img) return;

    average(img.small, { amount: 1 }).then((color) => {
      setBgColor(`rgba(${color[0]},${color[1]},${color[2]},0.2)`);
    });
  }, [data]);

  const year = currentParams.get("year");
  const month = currentParams.get("month");
  const week = currentParams.get("week");
  const fromUnix = currentParams.get("from");

  const mode: RangeMode = modeFromParams(currentParams);
  // The highlighted tab: on the charts, the rolling period, unless a
  // year, month, week or day was picked from the dropdowns or a link.
  const currentTab = calendar
    ? mode === "custom"
      ? ""
      : mode
    : year || month || week || fromUnix
      ? ""
      : (currentParams.get("period") ?? "day");

  const updateParams = (params: Record<string, string | null>) => {
    const nextParams = new URLSearchParams(location.search);

    for (const key in params) {
      const val = params[key];
      if (val !== null) {
        nextParams.set(key, val);
      } else {
        nextParams.delete(key);
      }
    }

    navigate(`/${endpoint}?${nextParams.toString()}`, { replace: false });
  };

  const thisYear = now.getFullYear();
  const selectedYear = year ? parseInt(year, 10) : thisYear;

  const monthLimit = monthsAvailable(selectedYear, now);
  const weekLimit = weeksAvailable(selectedYear, now);

  const handleSetPeriod = (p: string) => {
    if (calendar) {
      updateParams({ ...calendarParams(p as RangeMode), page: "1" });
      return;
    }
    updateParams({
      period: p,
      page: "1",
      year: null,
      month: null,
      week: null,
      from: null,
      to: null,
    });
  };
  const handleSetYear = (val: string) => {
    if (val == "") {
      updateParams({
        ...(calendar
          ? calendarParams("all_time")
          : {
              year: null,
              month: null,
              week: null,
              from: null,
              to: null,
            }),
        page: "1",
      });
      return;
    }
    const y = parseInt(val, 10);
    const yMonthLimit = monthsAvailable(y, now);
    const yWeekLimit = weeksAvailable(y, now);
    updateParams({
      period: null,
      page: "1",
      year: val,
      // Keep the month or week when the new year has it.
      month: month && parseInt(month, 10) <= yMonthLimit ? month : null,
      week:
        !month && week && parseInt(week, 10) <= yWeekLimit ? week : null,
      from: null,
      to: null,
    });
  };
  const handleSetMonth = (val: string) => {
    updateParams({
      period: null,
      page: "1",
      year: String(selectedYear),
      month: val || null,
      week: null,
      from: null,
      to: null,
    });
  };
  const handleSetWeek = (val: string) => {
    updateParams({
      period: null,
      page: "1",
      year: String(selectedYear),
      month: null,
      week: val || null,
      from: null,
      to: null,
    });
  };

  const setPage = (nextPage: number) =>
    updateParams({ page: String(Math.max(1, nextPage)) });

  // Up to the ISO week-year when Dec 29-31 is already in next year's week 1.
  const maxYear = latestYear(now);
  const yearLowerLimit = firstActivity?.getFullYear() ?? thisYear - 10;

  const yearOptions = Array.from(
    { length: Math.max(1, maxYear - yearLowerLimit + 1) },
    (_, i) => `${maxYear - i}`,
  );
  const monthOptions = Array.from({ length: monthLimit }, (_, i) => `${i + 1}`);
  const weekOptions = Array.from({ length: weekLimit }, (_, i) => `${i + 1}`);

  const getDateRange = (): string => {
    if (calendar || fromUnix || year) {
      return formatRange(currentParams, now);
    }
    const formatter = new Intl.DateTimeFormat(undefined, {
      year: "numeric",
      month: "long",
      day: "numeric",
    });
    const since = (d: Date) => `${formatter.format(d)} – ${formatter.format(now)}`;
    switch (currentParams.get("period") ?? "day") {
      case "day":
        return "Past 24 hours";
      case "week":
        return `Past 7 days, ${since(new Date(now.getTime() - 7 * 86400000))}`;
      case "month": {
        const from = new Date(now);
        from.setMonth(from.getMonth() - 1);
        return `Past month, ${since(from)}`;
      }
      case "year": {
        const from = new Date(now);
        from.setFullYear(from.getFullYear() - 1);
        return `Past year, ${since(from)}`;
      }
      case "all_time":
        return "All time";
      default:
        return "";
    }
  };

  // Step to the previous or next day, week, month or year.
  const prevStep = calendar ? stepParams(currentParams, -1, now) : null;
  const nextStep = calendar ? stepParams(currentParams, 1, now) : null;
  const prevRange = prevStep
    ? rangeFromParams(paramsWith(currentParams, prevStep), now)
    : null;
  const prevDisabled =
    !prevStep ||
    (firstActivity !== undefined &&
      prevRange !== null &&
      prevRange.to < firstActivity);
  const canStep = calendar && mode !== "all_time" && mode !== "custom";
  const stepLabel = mode === "all_time" || mode === "custom" ? "" : mode;

  return (
    <div
      className="w-full min-h-screen"
      style={{
        background: `linear-gradient(to bottom, ${bgColor}, transparent 600px)`,
      }}
    >
      <title>{pgTitle}</title>
      <meta property="og:title" content={pgTitle} />
      <meta name="description" content={pgTitle} />
      <div className="w-(100%-3) sm:w-17/20 mx-auto ml-3 sm:ml-18 mt-6 sm:mt-12">
        <h1>{title}</h1>
        <div className="flex flex-col items-start lg:flex-row sm:items-start gap-2 sm:gap-4">
          <PeriodSelector
            current={currentTab}
            setter={handleSetPeriod}
            disableCache
            reselectable={calendar}
          />
          <div className="flex gap-3">
            <select
              value={year ?? ""}
              onChange={(e) => handleSetYear(e.target.value)}
              className="px-2 py-1 rounded border border-gray-400"
              aria-label="Year"
            >
              <option value="">Year</option>
              {yearOptions.map((y) => (
                <option key={y} value={y}>
                  {y}
                </option>
              ))}
            </select>
            <select
              value={month ?? ""}
              onChange={(e) => handleSetMonth(e.target.value)}
              className="px-2 py-1 rounded border border-gray-400 disabled:opacity-50"
              aria-label="Month"
              disabled={monthLimit === 0 && !month}
              title={
                monthLimit === 0 && !month
                  ? `No month of ${selectedYear} has started yet`
                  : undefined
              }
            >
              <option value="">Month</option>
              {monthOptions.map((m) => (
                <option key={m} value={m}>
                  {new Intl.DateTimeFormat(undefined, { month: "short" }).format(
                    new Date(2000, parseInt(m, 10) - 1, 1),
                  )}
                </option>
              ))}
            </select>
            <select
              value={week ?? ""}
              onChange={(e) => handleSetWeek(e.target.value)}
              className="px-2 py-1 rounded border border-gray-400 disabled:opacity-50"
              aria-label="Week"
              disabled={weekLimit === 0 && !week}
              title={
                weekLimit === 0 && !week
                  ? `Week 1 of ${selectedYear} hasn't started yet`
                  : undefined
              }
            >
              <option value="">Week</option>
              {weekOptions.map((w) => (
                <option key={w} value={w}>
                  {w}
                </option>
              ))}
            </select>
          </div>
        </div>
        <div className="mt-2 flex items-center gap-2 text-sm text-color-fg-secondary">
          {canStep && (
            <button
              className="period-step"
              onClick={() => prevStep && updateParams({ ...prevStep, page: "1" })}
              disabled={prevDisabled}
              aria-label={`Previous ${stepLabel}`}
              title={`Previous ${stepLabel}`}
            >
              <ChevronLeft size={16} aria-hidden />
            </button>
          )}
          <p>{getDateRange()}</p>
          {canStep && (
            <button
              className="period-step"
              onClick={() => nextStep && updateParams({ ...nextStep, page: "1" })}
              disabled={!nextStep}
              aria-label={`Next ${stepLabel}`}
              title={`Next ${stepLabel}`}
            >
              <ChevronRight size={16} aria-hidden />
            </button>
          )}
        </div>
        <div className="mt-10 sm:mt-20 flex mx-auto justify-between">
          {render({
            data,
            page: currentPage,
            onNext: () => setPage(currentPage + 1),
            onPrev: () => setPage(currentPage - 1),
            onFirst: () => setPage(1),
          })}
        </div>
      </div>
    </div>
  );
}
