import ChartLayout, { chartApiParams } from "./ChartLayout";
import {
  redirect,
  useLoaderData,
  useRevalidator,
  type LoaderFunctionArgs,
} from "react-router";
import { deleteListen, type Listen, type PaginatedResponse } from "api/api";
import { useState } from "react";
import ListensTable from "~/components/ListensTable";
import { calendarFromPeriod } from "~/utils/listenRange";

export async function clientLoader({ request }: LoaderFunctionArgs) {
  const url = new URL(request.url);
  // Last Played shows calendar periods; a rolling period from an old link
  // means the day, week, month or year that contains today.
  const calendar = calendarFromPeriod(url.searchParams);
  if (calendar) {
    throw redirect(`${url.pathname}?${calendar.toString()}`);
  }

  // With no period, show the most recent listens.
  const params = chartApiParams(request, "all_time");

  const res = await fetch(`/apis/web/v1/listens?${params.toString()}`);
  if (!res.ok) {
    throw new Response("Failed to load listens", { status: 500 });
  }

  const listens: PaginatedResponse<Listen> = await res.json();
  return { listens };
}

export default function Listens() {
  const { listens: initialData } = useLoaderData<{
    listens: PaginatedResponse<Listen>;
  }>();

  const revalidator = useRevalidator();

  // Listens deleted on this page, hidden at once and then reloaded, so the
  // page refills and the next page starts where this one now ends. Keyed by
  // track and time: two listens can share a timestamp.
  const [deleted, setDeleted] = useState<Set<string>>(new Set());
  const listenKey = (l: Listen) => `${l.track.id}@${l.time}`;

  const handleDelete = async (listen: Listen) => {
    try {
      const res = await deleteListen(listen);
      if (res.ok) {
        setDeleted((prev) => new Set(prev).add(listenKey(listen)));
        revalidator.revalidate();
      } else {
        console.error("Failed to delete listen:", res.status);
      }
    } catch (err) {
      console.error("Error deleting listen:", err);
    }
  };

  return (
    <ChartLayout
      title="Last Played"
      initialData={initialData}
      endpoint="listens"
      calendar
      render={({ data, page, onNext, onPrev, onFirst }) => {
        const listens = data.items.filter((l) => !deleted.has(listenKey(l)));
        const pager = (page > 1 || data.has_next_page) && (
          <div className="flex gap-15 mx-auto">
            <button className="default" onClick={onPrev} disabled={page <= 1}>
              Prev
            </button>
            <button
              className="default"
              onClick={onNext}
              disabled={!data.has_next_page}
            >
              Next
            </button>
          </div>
        );

        // Every row here was deleted: wait for the reload to refill it.
        if (listens.length === 0 && data.items.length > 0) return null;

        if (listens.length === 0) {
          return (
            <div className="flex flex-col gap-4 text-sm md:text-[16px] w-11/12 max-w-[1000px]">
              {page > 1 ? (
                <>
                  <p className="text-(--color-fg-secondary)">
                    No more listens in this period.
                  </p>
                  <button className="default w-fit px-0!" onClick={onFirst}>
                    ← Back to the first page
                  </button>
                </>
              ) : (
                <p className="text-(--color-fg-secondary)">
                  No listens in this period.
                </p>
              )}
            </div>
          );
        }

        return (
          <div className="flex flex-col gap-5 text-sm md:text-[16px] w-11/12 max-w-[1000px]">
            {pager}
            <div>
              <ListensTable listens={listens} onDelete={handleDelete} />
            </div>
            {pager}
          </div>
        );
      }}
    />
  );
}
