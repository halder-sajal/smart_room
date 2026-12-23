import type { NextConfig } from "next";
import { PHASE_DEVELOPMENT_SERVER } from "next/constants";

// Production is a static export served by nginx, which also proxies /api to
// the controller (see nginx.conf). In development, next dev proxies /api.
export default function config(phase: string): NextConfig {
  if (phase === PHASE_DEVELOPMENT_SERVER) {
    const target = process.env.CONTROLLER_URL ?? "http://localhost:8080";
    return {
      compress: false, // keep the event stream unbuffered
      rewrites: async () => [{ source: "/api/:path*", destination: `${target}/api/:path*` }],
    };
  }
  return { output: "export", trailingSlash: true, images: { unoptimized: true } };
}
