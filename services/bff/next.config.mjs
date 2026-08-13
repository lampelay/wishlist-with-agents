// next.config.mjs — produced by the BFF-frontend agent.
// `output: "standalone"` keeps the runtime image slim for the Dockerfile
// devops will write. We do not write the Dockerfile from this slice.

/** @type {import('next').NextConfig} */
const nextConfig = {
  output: "standalone",
  reactStrictMode: true,
  poweredByHeader: false,
  // Per ADR 0004: the BFF is the only origin the browser talks to; no
  // external image hosts in slice 1. Add hostnames here when the catalog
  // CDN lands in slice 5.
  images: {
    remotePatterns: [],
  },
  // Experimental flags live here only when needed; keep production
  // config boring.
  experimental: {
    // typedRoutes will be enabled in slice 2 once the contract has
    // stabilised on the public surface.
  },
};

export default nextConfig;
