"use client";

import { useMemo } from "react";
import type { BoardView, Config, Device, DeviceView, Room } from "./api";
import { useLive, useResource } from "./live";

/** Rooms, devices, boards, settings and live status, kept fresh together. */
export function useHome() {
  const { status } = useLive();
  // Readings move with telemetry, so rooms refetch on each board report too.
  const rooms = useResource<Room[]>("/api/rooms", ["rooms", "boards", "telemetry"]);
  const devices = useResource<Device[]>("/api/devices", ["devices", "rooms"]);
  const boards = useResource<BoardView[]>("/api/boards", ["boards", "telemetry"]);
  const config = useResource<Config>("/api/config");

  return useMemo(() => {
    const roomList = rooms.data;
    const views = new Map<number, DeviceView>();
    status?.devices.forEach((v) => views.set(v.device_id, v));
    const boardName = (id: string | null | undefined) => {
      if (!id) return "no board";
      const b = boards.data?.find((x) => x.id === id);
      return b?.name ?? id;
    };
    return {
      rooms: roomList,
      devices: devices.data,
      boards: boards.data,
      config: config.data,
      status,
      view: (id: number) => views.get(id),
      boardName,
      error: rooms.error ?? devices.error,
      loading: !roomList || !devices.data,
      reload: () => {
        rooms.reload();
        devices.reload();
        boards.reload();
      },
    };
  }, [rooms, devices, boards, config.data, status]);
}

/** How far past the target a stopped unit restarts: + for cooling, − for heating. */
export function roomBand(devs: Device[], restart: number): number {
  if (devs.some((d) => d.enabled && d.thermal_effect === "cools")) return restart;
  if (devs.some((d) => d.enabled && d.thermal_effect === "heats")) return -restart;
  return 0;
}
