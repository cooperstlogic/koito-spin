import {
  useLoaderData,
  useNavigate,
  useNavigation,
  type LoaderFunctionArgs,
} from "react-router";
import {
  getLovedTracks,
  type LovedTrack,
  type PaginatedResponse,
} from "api/api";
import ArtistLinks from "~/components/ArtistLinks";
import MediaItem from "~/components/primitives/MediaItem";
import { siteTitle } from "~/branding";

export async function clientLoader({ request }: LoaderFunctionArgs) {
  const url = new URL(request.url);
  const page = Math.max(1, parseInt(url.searchParams.get("page") || "1", 10));
  try {
    return { loved: await getLovedTracks(page) };
  } catch {
    throw new Response("Failed to load loved tracks", { status: 500 });
  }
}

const dateFormat = new Intl.DateTimeFormat(undefined, {
  year: "numeric",
  month: "short",
  day: "numeric",
});

export default function Loved() {
  const { loved } = useLoaderData<{
    loved: PaginatedResponse<LovedTrack>;
  }>();
  const loading = useNavigation().state === "loading";
  const navigate = useNavigate();
  const page = loved.current_page;
  const title = `Loved Tracks - ${siteTitle}`;

  const pager = (
    <div className="flex gap-15 mx-auto">
      <button
        className="default"
        disabled={page <= 1 || loading}
        onClick={() => navigate(`/loved?page=${page - 1}`)}
      >
        Prev
      </button>
      <button
        className="default"
        disabled={!loved.has_next_page || loading}
        onClick={() => navigate(`/loved?page=${page + 1}`)}
      >
        Next
      </button>
    </div>
  );

  return (
    <div className="w-full min-h-screen">
      <title>{title}</title>
      <meta property="og:title" content={title} />
      <meta name="description" content={title} />
      <div className="w-(100%-3) sm:w-17/20 mx-auto ml-3 sm:ml-18 mt-6 sm:mt-12">
        <h1>Loved Tracks</h1>
        <p className="mt-2 text-sm color-fg-secondary">
          {loved.total_record_count} loved track
          {loved.total_record_count === 1 ? "" : "s"}, most recent first
        </p>
        <div
          className={`mt-10 sm:mt-14 flex flex-col gap-5 text-sm md:text-[16px] w-11/12 max-w-[1000px] ${loading ? "opacity-60" : ""}`}
        >
          {loved.items.length === 0 ? (
            <p className="color-fg-secondary">
              {page > 1 ? "No more loved tracks." : "No loved tracks yet."}
            </p>
          ) : (
            <>
              {(page > 1 || loved.has_next_page) && pager}
              <div className="flex flex-col gap-1 w-full">
                {loved.items.map((item, index) => (
                  <div key={item.track.id} className="mb-0.5">
                    <table className="table-fixed w-full sm:text-[15px] text-[13px] border-collapse">
                      <tbody>
                        <tr>
                          <td className="max-w-0 w-full pr-3 py-1">
                            <MediaItem
                              className="gap-2"
                              image={item.track.image}
                              link={`/track/${item.track.id}`}
                              size="sm"
                              title={item.track.title}
                              alt={item.track.title}
                              meta={
                                <ArtistLinks artists={item.track.artists} />
                              }
                              lazy
                            />
                          </td>
                          <td className="w-[110px] sm:w-[140px]">
                            <div
                              className="color-fg-secondary text-end"
                              title={`${item.listen_count} play${item.listen_count === 1 ? "" : "s"}`}
                            >
                              {dateFormat.format(
                                new Date(item.loved_at * 1000),
                              )}
                            </div>
                          </td>
                        </tr>
                      </tbody>
                    </table>
                    {index !== loved.items.length - 1 && (
                      <div className="border-b border-(--color-bg-tertiary) mt-2" />
                    )}
                  </div>
                ))}
              </div>
              {(page > 1 || loved.has_next_page) && pager}
            </>
          )}
        </div>
      </div>
    </div>
  );
}
