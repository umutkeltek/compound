"use client";

import { useCallback, useEffect, useRef, useState } from "react";

import { createLatestRead } from "@/lib/latest-read";
import type { LensGraph, LensId } from "@/lib/map/lens";

type LensRead = {
  key: string;
  graph: LensGraph | null;
  fetchedAt: string | null;
  error: string | null;
  loading: boolean;
};

function emptyRead(key: string): LensRead {
  return { key, graph: null, fetchedAt: null, error: null, loading: false };
}

/*
 * Poll the read-only lens route handler on an interval. The canvas owns its
 * data (NOT router.refresh(), which would reset React Flow pan/zoom). Seeds
 * from the SSR `initial` snapshot so first paint has no spinner; on lens/param
 * change it refetches immediately, then every `intervalMs`.
 */
export function useLensData(
  lens: LensId,
  initial: LensGraph | null,
  params?: Record<string, string>,
  intervalMs = 15_000,
) {
  const qs = params ? new URLSearchParams(params).toString() : "";
  const key = qs ? `/api/map/${lens}?${qs}` : `/api/map/${lens}`;
  const [read, setRead] = useState<LensRead>(() => initial?.lens === lens
    ? { ...emptyRead(key), graph: initial, fetchedAt: new Date().toISOString() }
    : emptyRead(key));
  const seededRef = useRef(initial?.lens === lens ? key : null);
  const [latestRead] = useState(createLatestRead);

  const refetch = useCallback(() => {
    setRead((previous) => ({ ...(previous.key === key ? previous : emptyRead(key)), loading: true }));
    return latestRead.run(
      async (signal) => {
        const response = await fetch(key, { cache: "no-store", signal });
        if (!response.ok) throw new Error(`HTTP ${response.status}`);
        return (await response.json()) as LensGraph;
      },
      (graph) => setRead({ key, graph, fetchedAt: new Date().toISOString(), error: null, loading: false }),
      (error) => setRead((previous) => ({
        ...previous,
        error: error instanceof Error ? error.message : "fetch failed",
        loading: false,
      })),
    );
  }, [key, latestRead]);

  useEffect(() => {
    if (seededRef.current === key) seededRef.current = null;
    else void refetch();
    const id = setInterval(() => {
      if (!latestRead.pending) void refetch();
    }, intervalMs);
    return () => {
      clearInterval(id);
      latestRead.cancel();
    };
  }, [intervalMs, key, latestRead, refetch]);

  const { graph, fetchedAt, error, loading } = read.key === key ? read : emptyRead(key);
  return { graph, fetchedAt, error, loading, refetch };
}
