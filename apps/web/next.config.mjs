/** @type {import('next').NextConfig} */
const nextConfig = {
  // Local/dev proxy: when API_ORIGIN is set (e.g. http://localhost:8099),
  // /api/* forwards to the Go API so `next dev`/`next start` behaves like
  // the Vercel deployment (vercel.json carries the same rewrite in prod).
  // Unset in production builds → no rewrite, vercel.json stays authoritative.
  ...(process.env.API_ORIGIN
    ? {
        async rewrites() {
          return [
            {
              source: '/api/:path*',
              destination: `${process.env.API_ORIGIN}/api/:path*`,
            },
          ];
        },
      }
    : {}),
};

export default nextConfig;
