import { useQuery } from "@tanstack/react-query";
import { apiFetch, type InterestBucket } from "api/api";
import { useTheme } from "~/hooks/useTheme";
import { Area, AreaChart, XAxis } from "recharts";
import CardHeader from "./primitives/CardHeader";

interface Props {
  buckets?: number;
  type: string;
  id: number;
}

// The axis labels each point with the middle of its bucket, in a format
// chosen by how much time the whole graph covers.
const labelFor = (span: number) => {
  const day = 24 * 60 * 60 * 1000;
  const fmt = new Intl.DateTimeFormat(
    undefined,
    span > 3 * 365 * day
      ? { year: "numeric" }
      : span > 90 * day
        ? { month: "short", year: "numeric" }
        : { month: "short", day: "numeric" },
  );
  return (t: number) => fmt.format(new Date(t));
};

// Up to four evenly spaced ticks, first and last always included, with
// repeats of the same label dropped.
const pickTicks = (times: number[], format: (t: number) => string) => {
  if (times.length < 2) return times;
  const count = Math.min(4, times.length);
  const ticks: number[] = [];
  let last = "";
  for (let i = 0; i < count; i++) {
    const t = times[Math.round((i * (times.length - 1)) / (count - 1))];
    const label = format(t);
    if (label !== last) ticks.push(t);
    last = label;
  }
  return ticks;
};

const getInterest = (args: { buckets: number; type: string; id: number }) =>
  apiFetch<InterestBucket[]>(
    `/apis/web/v1/${args.type.toLowerCase()}/${args.id}/interest`,
    args,
  );

export default function InterestGraph({ buckets = 16, type, id }: Props) {
  const args = {
    buckets,
    type: type,
    id: id,
  };
  const { isPending, isError, data, error } = useQuery({
    queryKey: ["interest", args],
    queryFn: () => getInterest(args),
  });

  const { theme } = useTheme();
  const color = theme.primary;

  const title = "Interest over time";

  if (isPending) {
    return <InterestGraphSkeleton />;
  } else if (isError) {
    return (
      <div className="w-[350px] sm:w-[550px]">
        <CardHeader>{title}</CardHeader>
        <p className="error">Error: {error.message}</p>
      </div>
    );
  }

  const points = data.map((b) => ({
    ...b,
    t:
      (new Date(b.bucket_start).getTime() + new Date(b.bucket_end).getTime()) /
      2,
  }));
  const times = points.map((p) => p.t);
  const format = labelFor(times[times.length - 1] - times[0]);
  const ticks = pickTicks(times, format);

  // Note: I would really like to have the animation for the graph, however
  // the line graph can get weirdly clipped before the animation is done
  // so I think I just have to remove it for now.

  return (
    <div className="flex flex-col items-start">
      <CardHeader isOffset>{title}</CardHeader>
      <div className="flex flex-col items-center w-[350px] sm:w-[514px] md:w-[550px] h-[150px] sm:h-[175px] text-[12px] p-6 card">
        <AreaChart
          style={{
            width: "100%",
            maxWidth: 450,
            overflow: "visible",
            height: "120px",
          }}
          data={points}
          margin={{ top: 20, bottom: 0, left: 12, right: 12 }}
        >
          <XAxis
            dataKey="t"
            type="number"
            scale="time"
            domain={["dataMin", "dataMax"]}
            ticks={ticks}
            axisLine={false}
            tickLine={false}
            tickMargin={6}
            interval={0}
            tick={({ x, y, payload }) => (
              // The first and last labels hang inward so the card edge
              // never clips them.
              <text
                x={x}
                y={y}
                dy={10}
                fill="var(--color-fg-tertiary)"
                fontSize={11}
                textAnchor={
                  payload.value === ticks[0]
                    ? "start"
                    : payload.value === ticks[ticks.length - 1]
                      ? "end"
                      : "middle"
                }
              >
                {format(payload.value)}
              </text>
            )}
            height={22}
          />
          <defs>
            <linearGradient id="colorGradient" x1="0" y1="0" x2="0" y2="1">
              <stop offset="5%" stopColor={color} stopOpacity={0.5} />
              <stop offset="95%" stopColor={color} stopOpacity={0} />
            </linearGradient>
          </defs>
          <Area
            dataKey="listen_count"
            type="natural"
            stroke="none"
            fill="url(#colorGradient)"
            animationDuration={0}
            animationEasing="ease-in-out"
            activeDot={false}
          />
          <Area
            dataKey="listen_count"
            type="natural"
            stroke={color}
            fill="none"
            strokeWidth={2}
            animationDuration={0}
            animationEasing="ease-in-out"
            dot={false}
            activeDot={false}
            style={{ filter: `drop-shadow(0px 0px 0px ${color})` }}
          />
        </AreaChart>
      </div>
    </div>
  );
}

export function InterestGraphSkeleton() {
  return (
    <div className="flex flex-col items-start">
      <CardHeader isOffset>Interest over time</CardHeader>
      <div className="flex flex-col items-center w-[350px] sm:w-[550px] h-[175px] text-[12px] p-6 card">
        <div className="w-full max-w-[450px] h-[120px] relative overflow-hidden rounded-(--border-radius) flex justify-around items-center">
          <div className="w-full h-3/4 bg rounded-(--border-radius) animate-pulse" />
        </div>
      </div>
    </div>
  );
}
