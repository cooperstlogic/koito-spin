import { useEffect, useState } from "react";
import { Heart } from "lucide-react";
import { loveTrack, unloveTrack } from "api/api";
import { useAppContext } from "~/providers/AppProvider";

interface Props {
  trackId: number;
  lovedAt: number; // unix seconds, 0 if not loved
  size?: number;
}

// A heart showing whether a track is loved. Logged in, it toggles the love;
// for visitors it only appears on loved tracks.
export default function LoveButton({ trackId, lovedAt, size = 24 }: Props) {
  const { user } = useAppContext();
  const [loved, setLoved] = useState(lovedAt);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => setLoved(lovedAt), [trackId, lovedAt]);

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
    const r = await (loved ? unloveTrack(trackId) : loveTrack(trackId));
    if (r.ok) {
      setLoved(loved ? 0 : Math.floor(Date.now() / 1000));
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
export function LovedHeart({
  lovedAt,
  size = 12,
  className = "",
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
      className={`inline-flex align-middle ml-1.5 ${className}`}
    >
      <Heart
        size={size}
        aria-hidden
        className="fill-(--color-primary) stroke-(--color-primary)"
      />
    </span>
  );
}
