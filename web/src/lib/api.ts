import type { components } from "./api-types";

type S = components["schemas"];
export type Room = S["Room"];
export type Device = S["Device"];
export type Command = S["Command"];
export type Role = S["Role"];
export type ThermalEffect = S["ThermalEffect"];
export type DeviceView = S["DeviceView"];
export type ControlStatus = S["ControlStatus"];
export type Options = S["Options"];
export type BoardView = S["BoardView"];
export type Reading = S["Reading"];
export type Config = S["Config"];
export type RoomSample = S["RoomSampleRow"];
export type Transmission = S["TransmissionRow"];
export type EventRow = S["EventRow"];
export type BoardStatusRow = S["BoardStatusRow"];
export type Page<T> = Omit<S["Page"], "rows"> & { rows: T[] };

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

type Init = { method?: "GET" | "POST" | "DELETE"; body?: unknown; signal?: AbortSignal };

/** Calls the controller. Errors carry the controller's own message for the user. */
export async function api<T>(path: string, init: Init = {}): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, {
      method: init.method ?? "GET",
      headers: init.body === undefined ? undefined : { "Content-Type": "application/json" },
      body: init.body === undefined ? undefined : JSON.stringify(init.body),
      signal: init.signal,
      cache: "no-store",
    });
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") throw e;
    throw new ApiError("Can't reach the controller. Check that it's running.", 0);
  }
  const text = await res.text();
  let data: unknown = undefined;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    /* not JSON: a proxy error page */
  }
  if (!res.ok) {
    const msg =
      data && typeof data === "object" && "error" in data
        ? String((data as { error: unknown }).error)
        : res.status === 502 || res.status === 504
          ? "Can't reach the controller. Check that it's running."
          : `Request failed (${res.status})`;
    throw new ApiError(msg, res.status);
  }
  return data as T;
}

export const post = <T = unknown>(path: string, body?: unknown, signal?: AbortSignal) =>
  api<T>(path, { method: "POST", body: body ?? {}, signal });
export const del = <T = unknown>(path: string) => api<T>(path, { method: "DELETE" });

/** Query string for the history endpoints: a window ending now. */
export function since(seconds: number, limit = 100000): string {
  const now = Math.floor(Date.now() / 1000);
  return `?from=${now - seconds}&limit=${limit}`;
}
