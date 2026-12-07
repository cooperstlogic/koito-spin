import { useEffect, useState } from "react";
import { Heart } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { loveAlbum, loveTrack, unloveAlbum, unloveTrack } from "api/api";
import { useAppContext } from "~/providers/AppProvider";

// The track or the album this heart is for: exactly one of the two.
type Props = (
  | { trackId: number; albumId?: never }
  | { albumId: number; trackId?: never }
) & {
  lovedAt: number; // unix seconds, 0 if not loved
  size?: number;
};

// A heart showing whether a track or album is loved. Logged in, it toggles
// the love; for visitors it only appears on loved ones.
export default function LoveButton({
  trackId,
  albumId,
  lovedAt,
  size = 24,
}: Props) {
  const isAlbum = albumId !== undefined;
  const id = isAlbum ? albumId : trackId!;
  const { user } = useAppContext();
  const queryClient = useQueryClient();
  const [loved, setLoved] = useState(lovedAt);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => setLoved(lovedAt), [id, isAlbum, lovedAt]);

  const label = loved
    ? `Loved on ${new Date(loved * 1000).toLocaleDateString()}`
    : "Love";
  const heart = (
    <Heart
      size={size}
      aria-hidden
      className={
        loved
          ? "fill-(--color-primary) stroke-(--color-primary)"
          : "stroke-(--color-fg-secondary) hover:stroke-(--color-primary)"
      }
    />
  );

  if (!user) {
    return loved ? (
      <span title={label} role="img" aria-label={label}>
        {heart}
      </span>
    ) : null;
  }

  const toggle = async () => {
    setBusy(true);
    setError("");
    const r = await (isAlbum
      ? loved
        ? unloveAlbum(id)
        : loveAlbum(id)
      : loved
        ? unloveTrack(id)
        : loveTrack(id));
    if (r.ok) {
      setLoved(loved ? 0 : Math.floor(Date.now() / 1000));
      // lists on this page show hearts too: Last Played, now playing and top
      // tracks for a track, top albums for an album
      const keys = isAlbum
        ? ["top/albums"]
        : ["last-listens", "now-playing", "now-last-listen", "top/tracks"];
      for (const key of keys) {
        queryClient.invalidateQueries({ queryKey: [key] });
      }
    } else {
      setError("Couldn't save the love. Try again.");
    }
    setBusy(false);
  };

  return (
    <button
      title={error || (loved ? `${label}. Click to unlove.` : label)}
      aria-label={loved ? "Unlove" : "Love"}
      aria-pressed={!!loved}
      className="hover:cursor-pointer disabled:opacity-50"
      disabled={busy}
      onClick={toggle}
    >
      {heart}
    </button>
  );
}

// A small filled heart for lists, shown only when the track is loved.
// className replaces the default left margin.
export function LovedHeart({
  lovedAt,
  size = 12,
  className = "ml-1.5",
}: {
  lovedAt?: number;
  size?: number;
  className?: string;
}) {
  if (!lovedAt) return null;
  const label = `Loved on ${new Date(lovedAt * 1000).toLocaleDateString()}`;
  return (
    <span
      title={label}
      role="img"
      aria-label={label}
      className={`inline-flex align-middle ${className}`}
    >
      <Heart
        size={size}
        aria-hidden
        className="fill-(--color-primary) stroke-(--color-primary)"
      />
    </span>
  );
}
