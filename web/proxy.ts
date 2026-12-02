import type { ProxyOptions } from "vite";

/**
 * Vite proxy key that matches `GET /?token=<secret>` and nothing else. It never
 * matches `/`, `/src/*`, or `/@vite/*`, so HMR works after the token redirect.
 */
export const tokenProxyKey = "^/\\?(?:.*&)?token=";

/**
 * Reports whether a request URL is the token redirect path that the Go server
 * handles. The URL includes its query string.
 */
export function isTokenPath(url: string): boolean {
  return new RegExp(tokenProxyKey).test(url);
}

/**
 * Returns the Origin header value to send to the Go server, or undefined to omit
 * the header. When origin equals `http://<host>` and host is `127.0.0.1:<port>`
 * or `localhost:<port>`, it returns targetOrigin. Any other origin is returned
 * unchanged, so the Go server still rejects cross-site requests. A missing origin
 * stays undefined.
 */
export function rewriteDevOrigin(
  origin: string | undefined,
  host: string | undefined,
  targetOrigin: string,
): string | undefined {
  if (origin === undefined) {
    return undefined;
  }
  if (host === undefined || !/^(127\.0\.0\.1|localhost):\d+$/.test(host)) {
    return origin;
  }
  return origin === `http://${host}` ? targetOrigin : origin;
}

/**
 * Returns the Vite dev server proxy map. `/api` goes to the Go server with idle
 * timeouts disabled so SSE streams stay open. The token redirect path goes to
 * the Go server too. Origin rewriting uses rewriteDevOrigin in a proxyReq hook.
 */
export function createDevProxy(
  targetOrigin: string,
): Record<string, ProxyOptions> {
  return {
    "/api": {
      target: targetOrigin,
      changeOrigin: true,
      timeout: 0,
      proxyTimeout: 0,
      configure: (proxy) => {
        proxy.on("proxyReq", (proxyReq, req) => {
          const origin = rewriteDevOrigin(
            req.headers.origin,
            req.headers.host,
            targetOrigin,
          );
          if (origin === undefined) {
            proxyReq.removeHeader("origin");
          } else {
            proxyReq.setHeader("origin", origin);
          }
        });
      },
    },
    [tokenProxyKey]: { target: targetOrigin, changeOrigin: true },
  };
}
