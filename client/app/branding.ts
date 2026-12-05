// Branding for rebranded builds, set at build time (Docker build args SITE_TITLE and SOURCE_URL).
// Icons come from the BRANDING build arg; see branding/README.md.
export const upstreamUrl = "https://github.com/gabehf/koito";

// Name shown in page titles, the footer and the About box.
export const siteTitle: string = import.meta.env.VITE_SITE_TITLE || "Koito";

// Where "View the source" points: the fork's repository, if this is one.
export const sourceUrl: string = import.meta.env.VITE_SOURCE_URL || upstreamUrl;

// True when built as a rebranded fork: the footer and About box then credit Koito.
export const isFork = siteTitle !== "Koito";

// Image on the 404 page: the branding folder's 404.svg if it has one (the Dockerfile sets this), else Koito's.
export const notFoundImage: string = import.meta.env.VITE_NOT_FOUND_IMAGE || "/yuu.jpg";
