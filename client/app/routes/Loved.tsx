import {
  Link,
  useLoaderData,
  useNavigate,
  useNavigation,
  type LoaderFunctionArgs,
} from "react-router";
import {
  getLovedAlbums,
  getLovedTracks,
  type LovedAlbum,
  type LovedTrack,
  type PaginatedResponse,
} from "api/api";
import ArtistLinks from "~/components/ArtistLinks";
import MediaItem from "~/components/primitives/MediaItem";
import { siteTitle } from "~/branding";

type Kind = "tracks" | "albums";

type LoaderData =
  | { kind: "tracks"; loved: PaginatedResponse<LovedTrack> }
  | { kind: "albums"; loved: PaginatedResponse<LovedAlbum> };

export async function clientLoader({
  request,
}: LoaderFunctionArgs): Promise<LoaderData> {
  const url = new URL(request.url);
  const page = Math.max(1, parseInt(url.searchParams.get("page") || "1", 10));
  const kind: Kind =
    url.searchParams.get("type") === "albums" ? "albums" : "tracks";
  try {
    return kind === "albums"
      ? { kind, loved: await getLovedAlbums(page) }
      : { kind, loved: await getLovedTracks(page) };
  } catch {
    throw new Response(`Failed to load loved ${kind}`, { status: 500 });
  }
}

const dateFormat = new Intl.DateTimeFormat(undefined, {
  year: "numeric",
  month: "short",
  day: "numeric",
});

// One row of the list: a track or an album, and when it was loved.
type Row = {
  id: number;
  link: string;
  title: string;
  image: LovedTrack["track"]["image"];
  meta: React.ReactNode;
  lovedAt: number;
  listenCount: number;
};

function rows(data: LoaderData): Row[] {
  if (data.kind === "albums") {
    return data.loved.items.map((item) => ({
      id: item.album.id,
      link: `/album/${item.album.id}`,
      title: item.album.title,
      image: item.album.image,
      meta: item.album.is_various_artists ? (
        "Various Artists"
      ) : item.album.artists?.length ? (
        <ArtistLinks artists={[item.album.artists[0]]} />
      ) : undefined,
      lovedAt: item.loved_at,
      listenCount: item.listen_count,
    }));
  }
  return data.loved.items.map((item) => ({
    id: item.track.id,
    link: `/track/${item.track.id}`,
    title: item.track.title,
    image: item.track.image,
    meta: <ArtistLinks artists={item.track.artists} />,
    lovedAt: item.loved_at,
    listenCount: item.listen_count,
  }));
}

export default function Loved() {
  const data = useLoaderData<LoaderData>();
  const { kind, loved } = data;
  const loading = useNavigation().state === "loading";
  const navigate = useNavigate();
  const page = loved.current_page;
  const noun = kind === "albums" ? "album" : "track";
  const heading = kind === "albums" ? "Loved Albums" : "Loved Tracks";
  const title = `${heading} - ${siteTitle}`;
  const items = rows(data);
  const pageURL = (p: number) =>
    `/loved?${kind === "albums" ? "type=albums&" : ""}page=${p}`;

  const tab = (k: Kind, label: string) => (
    <Link
      to={k === "albums" ? "/loved?type=albums" : "/loved"}
      aria-current={kind === k ? "page" : undefined}
      className={
        kind === k
          ? "color-fg border-b-2 border-(--color-primary) pb-1"
          : "color-fg-secondary hover:text-(--color-fg) pb-1"
      }
    >
      {label}
    </Link>
  );

  const pager = (
    <div className="flex gap-15 mx-auto">
      <button
        className="default"
        disabled={page <= 1 || loading}
        onClick={() => navigate(pageURL(page - 1))}
      >
        Prev
      </button>
      <button
        className="default"
        disabled={!loved.has_next_page || loading}
        onClick={() => navigate(pageURL(page + 1))}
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
        <h1>{heading}</h1>
        <nav className="mt-4 flex gap-6 text-sm sm:text-base">
          {tab("tracks", "Tracks")}
          {tab("albums", "Albums")}
        </nav>
        <p className="mt-4 text-sm color-fg-secondary">
          {loved.total_record_count} loved {noun}
          {loved.total_record_count === 1 ? "" : "s"}, most recent first
        </p>
        <div
          className={`mt-10 sm:mt-14 flex flex-col gap-5 text-sm md:text-[16px] w-11/12 max-w-[1000px] ${loading ? "opacity-60" : ""}`}
        >
          {items.length === 0 ? (
            <p className="color-fg-secondary">
              {page > 1 ? `No more loved ${noun}s.` : `No loved ${noun}s yet.`}
            </p>
          ) : (
            <>
              {(page > 1 || loved.has_next_page) && pager}
              <div className="flex flex-col gap-1 w-full">
                {items.map((item, index) => (
                  <div key={item.id} className="mb-0.5">
                    <table className="table-fixed w-full sm:text-[15px] text-[13px] border-collapse">
                      <tbody>
                        <tr>
                          <td className="max-w-0 w-full pr-3 py-1">
                            <MediaItem
                              className="gap-2"
                              image={item.image}
                              link={item.link}
                              size="sm"
                              title={item.title}
                              alt={item.title}
                              meta={item.meta}
                              lazy
                            />
                          </td>
                          <td className="w-[110px] sm:w-[140px]">
                            <div
                              className="color-fg-secondary text-end"
                              title={`${item.listenCount} play${item.listenCount === 1 ? "" : "s"}`}
                            >
                              {dateFormat.format(new Date(item.lovedAt * 1000))}
                            </div>
                          </td>
                        </tr>
                      </tbody>
                    </table>
                    {index !== items.length - 1 && (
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
