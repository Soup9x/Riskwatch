import {
  keepPreviousData,
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { appendLog } from "../lib/updates";
import { api } from "./client";
import type { Doc } from "../lib/openapi";
import type {
  CastRequest,
  CastSession,
  CastStatus,
  AutoSettingsInput,
  AutoSourceInput,
  RedZoneInput,
  BulkAction,
  ChannelInput,
  GuideMappingInput,
  GuideSettingsInput,
  GuideSourceInput,
  NotificationDestinationInput,
  TranscodeSettingsInput,
  LeagueInput,
  MySportsInput,
  ProviderInput,
  SyncRuleInput,
  UserInput,
  WatchPlanRequest,
} from "./types";

/** ApiError carries the server's stable error code and message. */
export class ApiError extends Error {
  constructor(
    public code: string,
    message: string,
  ) {
    super(message);
  }
}

type ErrBody = { error?: { code?: string; message?: string } } | undefined;

/** unwrap turns an openapi-fetch result into data or a thrown ApiError. */
function unwrap<T>(res: { data?: T; error?: unknown; response: Response }): T {
  if (res.error !== undefined || !res.response.ok) {
    const body = res.error as ErrBody;
    throw new ApiError(
      body?.error?.code ?? "http_" + res.response.status,
      body?.error?.message ?? res.response.statusText,
    );
  }
  return res.data as T;
}

export function useHealth() {
  return useQuery({
    queryKey: ["health"],
    queryFn: async () => {
      // 503 still carries a Health body, so surface either shape.
      const { data, error } = await api.GET("/health");
      const body = data ?? error;
      if (!body) throw new Error("empty health response");
      return body;
    },
    refetchInterval: 30_000,
  });
}

export function useSystemInfo() {
  return useQuery({
    queryKey: ["system-info"],
    queryFn: async () => unwrap(await api.GET("/system/info")),
  });
}

// ---- Updates (System -> Updates) ----

/**
 * useUpdateStatus polls the host updater's status: every 2 s while an update
 * is queued or running (Riskwatch restarts mid-way, so failures are expected
 * and polling carries on), every 5 s while a check is pending, else every
 * minute.
 */
export function useUpdateStatus(fast: boolean) {
  return useQuery({
    queryKey: ["system-update"],
    queryFn: async () => unwrap(await api.GET("/system/update")),
    refetchInterval: (q) => {
      const st = q.state.data;
      if (fast || st?.update?.state === "queued" || st?.update?.state === "running") return 2_000;
      if (st?.check?.pending) return 5_000;
      return 60_000;
    },
    refetchIntervalInBackground: true,
    retry: false,
  });
}

export function useStartUpdate() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/system/update")),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["system-update"] }),
  });
}

export function useCheckForUpdates() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/system/update/check")),
    onSuccess: (data) => qc.setQueryData(["system-update"], data),
  });
}

export function useUpdateHistory(enabled: boolean) {
  return useQuery({
    queryKey: ["system-update-history"],
    queryFn: async () => unwrap(await api.GET("/system/update/history")),
    enabled,
  });
}

/**
 * useUpdateLog follows the update log: it reads it once, then keeps reading
 * new lines every 1.5 s while follow is true. Errors (the server restarting)
 * are skipped; the next read picks up where the last one ended.
 */
export function useUpdateLog(follow: boolean) {
  const [text, setText] = useState("");
  const next = useRef(0);
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = async () => {
      let more = false;
      try {
        const res = await api.GET("/system/update/log", { params: { query: { offset: next.current } } });
        const c = res.data;
        if (c && !stopped) {
          next.current = c.next;
          if (c.text || c.reset) setText((prev) => appendLog(prev, c));
          more = c.text.length > 0 && c.next - c.offset >= 64 << 10;
        }
      } catch {
        // The server is restarting; try again on the next tick.
      }
      if (!stopped && (follow || more)) timer = setTimeout(read, more ? 0 : 1_500);
    };
    void read();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [follow]);
  return text;
}

/** useOpenAPI loads this server's API description for the API docs page. */
export function useOpenAPI() {
  return useQuery({
    queryKey: ["openapi"],
    queryFn: async () => unwrap(await api.GET("/openapi.json")) as Doc,
    staleTime: Infinity,
  });
}

// ---- Providers ----

export function useProviders() {
  return useQuery({
    queryKey: ["providers"],
    queryFn: async () => unwrap(await api.GET("/providers")),
    // Poll faster while any provider is refreshing.
    refetchInterval: (q) =>
      q.state.data?.some((p) => p.refreshing) ? 2_000 : 30_000,
  });
}

export function useProviderRefreshes(id: number | null) {
  return useQuery({
    queryKey: ["providers", id, "refreshes"],
    enabled: id !== null,
    queryFn: async () =>
      unwrap(
        await api.GET("/providers/{id}/refreshes", {
          params: { path: { id: id! } },
        }),
      ),
  });
}

/** useGroupsOf lists the stream groups of one provider, or of every provider (id 0) added up. */
export function useGroupsOf(providerId: number) {
  const providers = useProviders();
  const ids =
    providerId > 0 ? [providerId] : (providers.data ?? []).map((p) => p.id);
  const results = useQueries({
    queries: ids.map((id) => ({
      queryKey: ["providers", id, "groups"],
      queryFn: async () =>
        unwrap(
          await api.GET("/providers/{id}/groups", { params: { path: { id } } }),
        ),
    })),
  });
  const pending =
    (providerId === 0 && providers.isPending) ||
    results.some((r) => r.isPending);
  const error = providers.error ?? results.find((r) => r.error)?.error ?? null;
  return { lists: results.map((r) => r.data ?? []), pending, error };
}

/** useInvalidateCatalog refreshes everything derived from providers. */
function useInvalidateCatalog() {
  const qc = useQueryClient();
  return () => {
    for (const key of [
      "providers",
      "streams",
      "channels",
      "channel-groups",
      "sync-rules",
      "search",
      "guide",
    ]) {
      void qc.invalidateQueries({ queryKey: [key] });
    }
  };
}

export function useSaveProvider() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({ id, input }: { id?: number; input: ProviderInput }) =>
      id
        ? unwrap(
            await api.PATCH("/providers/{id}", {
              params: { path: { id } },
              body: input,
            }),
          )
        : unwrap(await api.POST("/providers", { body: input })),
    onSuccess: invalidate,
  });
}

export function useDeleteProvider() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(await api.DELETE("/providers/{id}", { params: { path: { id } } })),
    onSuccess: invalidate,
  });
}

export function useRefreshProvider() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({ id, force }: { id: number; force?: boolean }) =>
      unwrap(
        await api.POST("/providers/{id}/refresh", {
          params: { path: { id }, query: { force } },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useUploadPlaylist() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({
      id,
      file,
      force,
    }: {
      id: number;
      file: File;
      force?: boolean;
    }) =>
      unwrap(
        await api.POST("/providers/{id}/upload", {
          params: { path: { id }, query: { force } },
          body: file as unknown as string,
          bodySerializer: (b) => b as unknown as BodyInit,
          headers: { "Content-Type": "application/octet-stream" },
        }),
      ),
    onSuccess: invalidate,
  });
}

// ---- Streams and search ----

export type StreamQuery = {
  provider_id?: number;
  group?: string;
  q?: string;
  unassigned?: boolean;
  limit?: number;
  offset?: number;
};

export function useStreams(query: StreamQuery, enabled = true) {
  return useQuery({
    queryKey: ["streams", query],
    enabled,
    placeholderData: keepPreviousData,
    queryFn: async () =>
      unwrap(await api.GET("/streams", { params: { query } })),
  });
}

export type StreamHealthQuery = { provider_id?: number; sort?: "worst" | "best"; limit?: number; offset?: number };

export function useStreamHealth(query: StreamHealthQuery) {
  return useQuery({
    queryKey: ["stream-health", query],
    placeholderData: keepPreviousData,
    refetchInterval: 60_000,
    queryFn: async () => unwrap(await api.GET("/stream-health", { params: { query } })),
  });
}

export function useResetStreamHealth() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => unwrap(await api.DELETE("/stream-health/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["stream-health"] });
      void qc.invalidateQueries({ queryKey: ["channels"] });
    },
  });
}

export type StreamCheckQuery = { verdict?: "match" | "wrong" | "unknown"; current?: boolean; limit?: number; offset?: number };

/** useStreamChecks lists wrong-game (caption) checks; it polls faster while one runs. */
export function useStreamChecks(query: StreamCheckQuery) {
  return useQuery({
    queryKey: ["stream-checks", query],
    placeholderData: keepPreviousData,
    refetchInterval: (q) => ((q.state.data?.running.length ?? 0) > 0 ? 5_000 : 60_000),
    queryFn: async () => unwrap(await api.GET("/stream-checks", { params: { query } })),
  });
}

export function useUpdateStreamCheckSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { enabled?: boolean; open_streams?: boolean }) =>
      unwrap(await api.PATCH("/stream-checks/settings", { body })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["stream-checks"] }),
  });
}

/** useRecheckStream starts a caption check in the background; the lists poll until it ends. */
export function useRecheckStream() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      unwrap(await api.POST("/stream-checks/{id}/recheck", { params: { path: { id } } }));
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["stream-checks"] });
      // The channel editor shows the result once the check ends (about a minute).
      setTimeout(() => void qc.invalidateQueries({ queryKey: ["channels"] }), 60_000);
      setTimeout(() => void qc.invalidateQueries({ queryKey: ["channels"] }), 100_000);
    },
  });
}

export function useSetStreamCheckIgnored() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, ignored }: { id: number; ignored: boolean }) =>
      unwrap(await api.PUT("/stream-checks/{id}/ignored", { params: { path: { id } }, body: { ignored } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["stream-checks"] });
      void qc.invalidateQueries({ queryKey: ["channels"] });
    },
  });
}

/** useWaitingScreens lists the providers' waiting screens Riskwatch has learned. */
export function useWaitingScreens() {
  return useQuery({
    queryKey: ["waiting-screens"],
    refetchInterval: 60_000,
    queryFn: async () => unwrap(await api.GET("/waiting-screens")),
  });
}

/** useMarkWaitingScreen teaches (waiting true) or dismisses (false) what a channel or feed shows now. */
export function useMarkWaitingScreen() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { channel_id?: number; stream_id?: number; waiting: boolean }) =>
      unwrap(await api.POST("/waiting-screens/mark", { body })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["waiting-screens"] });
      void qc.invalidateQueries({ queryKey: ["channels"] });
      void qc.invalidateQueries({ queryKey: ["sports"] });
    },
  });
}

/** useAVSync: the sound offset of a stream, or of the stream a channel plays now. */
export function useAVSync(target: { channel_id?: number; stream_id?: number }, enabled: boolean) {
  return useQuery({
    queryKey: ["av-sync", target.channel_id ?? 0, target.stream_id ?? 0],
    queryFn: async () => unwrap(await api.GET("/av-sync", { params: { query: target } })),
    enabled,
    retry: false,
  });
}

export function useSetAVSync() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { channel_id?: number; stream_id?: number; offset_ms: number; group?: boolean }) =>
      unwrap(await api.PUT("/av-sync", { body })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["av-sync"] }),
  });
}

export function useSetWaitingScreenIgnored() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, ignored }: { id: number; ignored: boolean }) =>
      unwrap(await api.PUT("/waiting-screens/{id}/ignored", { params: { path: { id } }, body: { ignored } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["waiting-screens"] }),
  });
}

export function useDeleteWaitingScreen() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => unwrap(await api.DELETE("/waiting-screens/{id}", { params: { path: { id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["waiting-screens"] }),
  });
}

export function useSearch(q: string) {
  return useQuery({
    queryKey: ["search", q],
    enabled: q.trim() !== "",
    placeholderData: keepPreviousData,
    queryFn: async () =>
      unwrap(await api.GET("/search", { params: { query: { q, limit: 50 } } })),
  });
}

// ---- Channels and groups ----

export type ChannelState = "live" | "upcoming" | "ended" | "regular";
export type ChannelQuery = {
  group_id?: number;
  ungrouped?: boolean;
  q?: string;
  state?: ChannelState[];
  counts?: boolean;
  limit?: number;
  offset?: number;
};

export function useChannels(query: ChannelQuery) {
  return useQuery({
    queryKey: ["channels", "list", query],
    placeholderData: keepPreviousData,
    queryFn: async () =>
      unwrap(await api.GET("/channels", { params: { query } })),
  });
}

export function useChannel(id: number | null) {
  return useQuery({
    queryKey: ["channels", "one", id],
    enabled: id !== null,
    queryFn: async () =>
      unwrap(
        await api.GET("/channels/{id}", { params: { path: { id: id! } } }),
      ),
  });
}

export function useSaveChannel() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({ id, input }: { id?: number; input: ChannelInput }) =>
      id
        ? unwrap(
            await api.PATCH("/channels/{id}", {
              params: { path: { id } },
              body: input,
            }),
          )
        : unwrap(await api.POST("/channels", { body: input })),
    onSuccess: invalidate,
  });
}

export function useSetChannelStreams() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({
      id,
      streamIds,
    }: {
      id: number;
      streamIds: number[];
    }) =>
      unwrap(
        await api.PUT("/channels/{id}/streams", {
          params: { path: { id } },
          body: { stream_ids: streamIds },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useDeleteChannel() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(await api.DELETE("/channels/{id}", { params: { path: { id } } })),
    onSuccess: invalidate,
  });
}

export function useBulkChannels() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async (body: BulkAction) =>
      unwrap(await api.POST("/channels/bulk", { body })),
    onSuccess: invalidate,
  });
}

export function useChannelGroups() {
  return useQuery({
    queryKey: ["channel-groups"],
    queryFn: async () => unwrap(await api.GET("/channel-groups")),
  });
}

export function useSaveGroup() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({ id, name }: { id?: number; name: string }) =>
      id
        ? unwrap(
            await api.PATCH("/channel-groups/{id}", {
              params: { path: { id } },
              body: { name },
            }),
          )
        : unwrap(await api.POST("/channel-groups", { body: { name } })),
    onSuccess: invalidate,
  });
}

export function useDeleteGroup() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(
        await api.DELETE("/channel-groups/{id}", { params: { path: { id } } }),
      ),
    onSuccess: invalidate,
  });
}

// ---- Sync rules ----

export function useSyncRules() {
  return useQuery({
    queryKey: ["sync-rules"],
    queryFn: async () => unwrap(await api.GET("/sync-rules")),
  });
}

export function useSaveRule() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({ id, input }: { id?: number; input: SyncRuleInput }) =>
      id
        ? unwrap(
            await api.PATCH("/sync-rules/{id}", {
              params: { path: { id } },
              body: input,
            }),
          )
        : unwrap(await api.POST("/sync-rules", { body: input })),
    onSuccess: invalidate,
  });
}

export function useDeleteRule() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(
        await api.DELETE("/sync-rules/{id}", { params: { path: { id } } }),
      ),
    onSuccess: invalidate,
  });
}

export function useApplyRules() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/sync-rules/apply")),
    onSuccess: invalidate,
  });
}

export function useRulePreview(
  input: SyncRuleInput & { rule_id?: number },
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["sync-rules", "preview", input],
    enabled,
    placeholderData: keepPreviousData,
    retry: false,
    queryFn: async () =>
      unwrap(await api.POST("/sync-rules/preview", { body: input })),
  });
}

// ---- Guide (EPG) ----

/** useInvalidateGuide refreshes everything derived from guide data. */
function useInvalidateGuide() {
  const qc = useQueryClient();
  return () => void qc.invalidateQueries({ queryKey: ["guide"] });
}

export type GuideQuery = {
  start?: string;
  hours?: number;
  group_id?: number;
  q?: string;
  limit?: number;
  offset?: number;
};

export function useGuide(query: GuideQuery) {
  return useQuery({
    queryKey: ["guide", "grid", query],
    placeholderData: keepPreviousData,
    queryFn: async () => unwrap(await api.GET("/guide", { params: { query } })),
    refetchInterval: 5 * 60_000,
  });
}

export function useGuideSources() {
  return useQuery({
    queryKey: ["guide", "sources"],
    queryFn: async () => unwrap(await api.GET("/guide/sources")),
    refetchInterval: (q) =>
      q.state.data?.some((s) => s.refreshing) ? 2_000 : 30_000,
  });
}

export function useGuideRefreshes(id: number | null) {
  return useQuery({
    queryKey: ["guide", "sources", id, "refreshes"],
    enabled: id !== null,
    queryFn: async () =>
      unwrap(
        await api.GET("/guide/sources/{id}/refreshes", {
          params: { path: { id: id! } },
        }),
      ),
  });
}

export function useSaveGuideSource() {
  const invalidate = useInvalidateGuide();
  return useMutation({
    mutationFn: async ({
      id,
      input,
    }: {
      id?: number;
      input: GuideSourceInput;
    }) =>
      id
        ? unwrap(
            await api.PATCH("/guide/sources/{id}", {
              params: { path: { id } },
              body: input,
            }),
          )
        : unwrap(await api.POST("/guide/sources", { body: input })),
    onSuccess: invalidate,
  });
}

export function useDeleteGuideSource() {
  const invalidate = useInvalidateGuide();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(
        await api.DELETE("/guide/sources/{id}", { params: { path: { id } } }),
      ),
    onSuccess: invalidate,
  });
}

export function useRefreshGuideSource() {
  const invalidate = useInvalidateGuide();
  return useMutation({
    mutationFn: async ({ id, force }: { id: number; force?: boolean }) =>
      unwrap(
        await api.POST("/guide/sources/{id}/refresh", {
          params: { path: { id }, query: { force } },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useUploadGuide() {
  const invalidate = useInvalidateGuide();
  return useMutation({
    mutationFn: async ({
      id,
      file,
      force,
    }: {
      id: number;
      file: File;
      force?: boolean;
    }) =>
      unwrap(
        await api.POST("/guide/sources/{id}/upload", {
          params: { path: { id }, query: { force } },
          body: file as unknown as string,
          bodySerializer: (b) => b as unknown as BodyInit,
          headers: { "Content-Type": "application/octet-stream" },
        }),
      ),
    onSuccess: invalidate,
  });
}

export type GuideMappingQuery = {
  status?: "matched" | "review" | "unmatched" | "manual" | "dummy" | "none";
  group_id?: number;
  q?: string;
  limit?: number;
  offset?: number;
};

export function useGuideMappings(query: GuideMappingQuery) {
  return useQuery({
    queryKey: ["guide", "mappings", query],
    placeholderData: keepPreviousData,
    queryFn: async () =>
      unwrap(await api.GET("/guide/mappings", { params: { query } })),
  });
}

export function useGuideChannels(
  query: { q?: string; source_id?: number; limit?: number },
  enabled = true,
) {
  return useQuery({
    queryKey: ["guide", "channels", query],
    enabled,
    placeholderData: keepPreviousData,
    queryFn: async () =>
      unwrap(await api.GET("/guide/channels", { params: { query } })),
  });
}

export function useGuideSuggestions(channelId: number | null) {
  return useQuery({
    queryKey: ["guide", "suggestions", channelId],
    enabled: channelId !== null,
    queryFn: async () =>
      unwrap(
        await api.GET("/channels/{id}/guide/suggestions", {
          params: { path: { id: channelId! } },
        }),
      ),
  });
}

export function useSetChannelGuide() {
  const invalidate = useInvalidateGuide();
  return useMutation({
    mutationFn: async ({
      id,
      input,
    }: {
      id: number;
      input: GuideMappingInput;
    }) =>
      unwrap(
        await api.PUT("/channels/{id}/guide", {
          params: { path: { id } },
          body: input,
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useRunGuideMatch() {
  const invalidate = useInvalidateGuide();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/guide/match")),
    onSuccess: invalidate,
  });
}

export function useGuideSettings() {
  return useQuery({
    queryKey: ["guide", "settings"],
    queryFn: async () => unwrap(await api.GET("/guide/settings")),
  });
}

export function useSaveGuideSettings() {
  const invalidate = useInvalidateGuide();
  return useMutation({
    mutationFn: async (body: GuideSettingsInput) =>
      unwrap(await api.PATCH("/guide/settings", { body })),
    onSuccess: invalidate,
  });
}

// ---- Sign-in and account ----

export function useAuthStatus() {
  return useQuery({
    queryKey: ["auth-status"],
    queryFn: async () => unwrap(await api.GET("/auth/status")),
    staleTime: 60_000,
  });
}

/** useResetAll drops cached data after signing in or out (another user may
 * see different things) and refetches what is on screen. */
function useResetAll() {
  const qc = useQueryClient();
  return () => void qc.resetQueries();
}

/** useLogin signs in. When the account has two-factor sign-in the result
 * is a challenge (nothing is reset yet); otherwise it is the user. */
export function useLogin() {
  const reset = useResetAll();
  return useMutation({
    mutationFn: async (body: { username: string; password: string }) =>
      unwrap(await api.POST("/auth/login", { body })),
    onSuccess: (data) => {
      if (!("two_factor_required" in data)) reset();
    },
  });
}

export function useLoginTwoFactor() {
  const reset = useResetAll();
  return useMutation({
    mutationFn: async (body: { challenge: string; code: string }) =>
      unwrap(await api.POST("/auth/login/2fa", { body })),
    onSuccess: reset,
  });
}

export function useSetup() {
  const reset = useResetAll();
  return useMutation({
    mutationFn: async (body: { username: string; password: string }) =>
      unwrap(await api.POST("/auth/setup", { body })),
    onSuccess: reset,
  });
}

export function useLogout() {
  const reset = useResetAll();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/auth/logout")),
    onSettled: reset,
  });
}

export function useChangePassword() {
  return useMutation({
    mutationFn: async (body: {
      current_password: string;
      new_password: string;
    }) => unwrap(await api.PUT("/me/password", { body })),
  });
}

export function useMyOutputs() {
  return useQuery({
    queryKey: ["me", "outputs"],
    queryFn: async () => unwrap(await api.GET("/me/outputs")),
    staleTime: 5 * 60_000,
  });
}

export function useRotateMyOutputs() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/me/outputs/rotate")),
    onSuccess: (data) => qc.setQueryData(["me", "outputs"], data),
  });
}

export function useAPIKeys() {
  return useQuery({
    queryKey: ["me", "api-keys"],
    queryFn: async () => unwrap(await api.GET("/me/api-keys")),
  });
}

export function useCreateAPIKey() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (name: string) =>
      unwrap(await api.POST("/me/api-keys", { body: { name } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["me", "api-keys"] }),
  });
}

/** useApproveTV pairs the TV app showing a code with this account. */
export function useApproveTV() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (code: string) => unwrap(await api.POST("/me/tv/pair", { body: { code } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["me", "api-keys"] }),
  });
}

/** useInstallRoku sideloads the Roku channel onto a Roku in developer mode (admins). */
export function useInstallRoku() {
  return useMutation({
    mutationFn: async (body: { host: string; password: string; server: string }) =>
      unwrap(await api.POST("/tv/roku/install", { body })),
  });
}

export function useDeleteAPIKey() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(
        await api.DELETE("/me/api-keys/{id}", { params: { path: { id } } }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["me", "api-keys"] }),
  });
}

// ---- Users (admin) ----

export function useUsers() {
  return useQuery({
    queryKey: ["users"],
    queryFn: async () => unwrap(await api.GET("/users")),
  });
}

export function useSaveUser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, input }: { id?: number; input: UserInput }) =>
      id
        ? unwrap(
            await api.PATCH("/users/{id}", {
              params: { path: { id } },
              body: input,
            }),
          )
        : unwrap(await api.POST("/users", { body: input })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["users"] }),
  });
}

export function useDeleteUser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(await api.DELETE("/users/{id}", { params: { path: { id } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["users"] }),
  });
}

export function useRotateUserOutputs() {
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(
        await api.POST("/users/{id}/outputs/rotate", {
          params: { path: { id } },
        }),
      ),
  });
}

// ---- Dashboard (admin) ----

export function useDashboard() {
  return useQuery({
    queryKey: ["dashboard"],
    queryFn: async () =>
      unwrap(
        await api.GET("/dashboard", { params: { query: { events: 200 } } }),
      ),
    refetchInterval: 5_000,
  });
}

export function useKickViewer() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(
        await api.DELETE("/dashboard/viewers/{id}", {
          params: { path: { id } },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["dashboard"] }),
  });
}

// ---- Notifications (admin) ----

export function useNotificationTopics() {
  return useQuery({
    queryKey: ["notification-topics"],
    queryFn: async () => unwrap(await api.GET("/notifications/topics")),
    staleTime: Infinity,
  });
}

/** Shared destinations are the admin's; "mine" are the signed-in user's own (game reminders only). */
export type DestinationScope = "shared" | "mine";

const destKey = (scope: DestinationScope) => [
  "notification-destinations",
  scope,
];

export function useNotificationDestinations(
  scope: DestinationScope = "shared",
) {
  return useQuery({
    queryKey: destKey(scope),
    queryFn: async () =>
      scope === "mine"
        ? unwrap(await api.GET("/me/notifications/destinations"))
        : unwrap(await api.GET("/notifications/destinations")),
  });
}

export function useSaveNotificationDestination(
  scope: DestinationScope = "shared",
) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({
      id,
      input,
    }: {
      id?: number;
      input: NotificationDestinationInput;
    }) => {
      const path = { params: { path: { id: id ?? 0 } }, body: input };
      if (scope === "mine") {
        return id
          ? unwrap(await api.PATCH("/me/notifications/destinations/{id}", path))
          : unwrap(
              await api.POST("/me/notifications/destinations", { body: input }),
            );
      }
      return id
        ? unwrap(await api.PATCH("/notifications/destinations/{id}", path))
        : unwrap(
            await api.POST("/notifications/destinations", { body: input }),
          );
    },
    onSuccess: () =>
      qc.invalidateQueries({ queryKey: ["notification-destinations"] }),
  });
}

export function useDeleteNotificationDestination(
  scope: DestinationScope = "shared",
) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      const params = { params: { path: { id } } };
      return scope === "mine"
        ? unwrap(
            await api.DELETE("/me/notifications/destinations/{id}", params),
          )
        : unwrap(await api.DELETE("/notifications/destinations/{id}", params));
    },
    onSuccess: () =>
      qc.invalidateQueries({ queryKey: ["notification-destinations"] }),
  });
}

export function useTestNotificationDestination(
  scope: DestinationScope = "shared",
) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      const params = { params: { path: { id } } };
      return scope === "mine"
        ? unwrap(
            await api.POST("/me/notifications/destinations/{id}/test", params),
          )
        : unwrap(
            await api.POST("/notifications/destinations/{id}/test", params),
          );
    },
    // The outcome is stored on the destination either way.
    onSettled: () => qc.invalidateQueries({ queryKey: destKey(scope) }),
  });
}

/** The server's Web Push key ("" when push is off). */
export function usePushKey() {
  return useQuery({
    queryKey: ["push-key"],
    queryFn: async () => unwrap(await api.GET("/notifications/push-key")),
    staleTime: Infinity,
  });
}

/** Shared destinations an admin opened to game reminders, which any user may choose. */
export function useOfferedDestinations() {
  return useQuery({
    queryKey: ["notification-destinations", "offered"],
    queryFn: async () => unwrap(await api.GET("/me/notifications/shared")),
  });
}

// ---- Transcoding ----

export function useTranscode() {
  return useQuery({
    queryKey: ["transcode"],
    queryFn: async () => unwrap(await api.GET("/transcode")),
    staleTime: 60_000,
  });
}

export function useUpdateTranscode() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (input: TranscodeSettingsInput) =>
      unwrap(await api.PATCH("/transcode", { body: input })),
    onSuccess: (data) => qc.setQueryData(["transcode"], data),
  });
}

// ---- Player: multiview and channel switcher ----

async function fetchWatchPlan(body: WatchPlanRequest) {
  return unwrap(await api.POST("/watch/plan", { body }));
}

/** usePlanWatch asks, before the player opens anything, whether a set of
 * tiles fits the provider connection limits and the user's stream limit. */
export function usePlanWatch() {
  return useMutation({ mutationFn: fetchWatchPlan });
}

/** useWatchPlans checks several candidate changes at once (the "make room"
 * choices when a change doesn't fit). */
export function useWatchPlans(bodies: WatchPlanRequest[]) {
  return useQueries({
    queries: bodies.map((body) => ({
      queryKey: ["watch", "plan", body],
      queryFn: () => fetchWatchPlan(body),
      staleTime: 5_000,
    })),
  });
}

/** useConnections is what the tiles playing now use, for the multiview
 * connection meter; refreshed every 20 s while it is shown. */
export function useConnections(body: WatchPlanRequest, enabled: boolean) {
  return useQuery({
    queryKey: ["watch", "connections", body],
    enabled,
    placeholderData: keepPreviousData,
    queryFn: () => fetchWatchPlan(body),
    refetchInterval: 20_000,
  });
}

// ---- Sports (M4) ----

export type SportsEventQuery = {
  from?: string;
  to?: string;
  league_id?: number;
  team_id?: number;
  q?: string;
  status?: "scheduled" | "live" | "final" | "postponed" | "canceled";
  followed?: boolean;
  meeting_of?: number;
  watch?: boolean;
  limit?: number;
  offset?: number;
};

export function useSportsEvents(query: SportsEventQuery) {
  return useQuery({
    queryKey: ["sports", "events", query],
    placeholderData: keepPreviousData,
    queryFn: async () =>
      unwrap(await api.GET("/sports/events", { params: { query } })),
    refetchInterval: 60_000,
  });
}

export function useSportsEvent(id: number | null) {
  return useQuery({
    queryKey: ["sports", "event", id],
    enabled: id !== null,
    queryFn: async () =>
      unwrap(
        await api.GET("/sports/events/{id}", { params: { path: { id: id! } } }),
      ),
    refetchInterval: 60_000,
  });
}

export function useSportsTeams(
  query: { league_id?: number; q?: string; limit?: number },
  enabled = true,
) {
  return useQuery({
    queryKey: ["sports", "teams", query],
    enabled,
    placeholderData: keepPreviousData,
    queryFn: async () =>
      unwrap(await api.GET("/sports/teams", { params: { query } })),
  });
}

/** useMySports is the user's followed teams and leagues and spoiler-free setting. */
export function useMySports() {
  return useQuery({
    queryKey: ["me", "sports"],
    queryFn: async () => unwrap(await api.GET("/me/sports")),
    staleTime: 60_000,
  });
}

export function useUpdateMySports() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: MySportsInput) =>
      unwrap(await api.PATCH("/me/sports", { body })),
    onSuccess: (data) => {
      qc.setQueryData(["me", "sports"], data);
      // Followed-only lists change with the follows.
      void qc.invalidateQueries({ queryKey: ["sports", "events"] });
    },
  });
}

export function useLeagues() {
  return useQuery({
    queryKey: ["sports", "leagues"],
    queryFn: async () => unwrap(await api.GET("/sports/leagues")),
    refetchInterval: (q) =>
      q.state.data?.some((l) => l.refreshing) ? 2_000 : 30_000,
  });
}

/** TheSportsDB leagues by name (catalog first, then TheSportsDB's full list). */
export function useSearchTSDBLeagues(q: string, enabled = true) {
  return useQuery({
    queryKey: ["sports", "tsdb-leagues", q],
    enabled,
    staleTime: 5 * 60_000,
    placeholderData: (prev) => prev,
    queryFn: async () =>
      unwrap(
        await api.GET("/sports/thesportsdb/leagues", {
          params: { query: { q } },
        }),
      ),
  });
}

export function useSportsCatalog(enabled = true) {
  return useQuery({
    queryKey: ["sports", "catalog"],
    enabled,
    staleTime: Infinity,
    queryFn: async () => unwrap(await api.GET("/sports/catalog")),
  });
}

export function useLeagueRefreshes(id: number | null) {
  return useQuery({
    queryKey: ["sports", "leagues", id, "refreshes"],
    enabled: id !== null,
    queryFn: async () =>
      unwrap(
        await api.GET("/sports/leagues/{id}/refreshes", {
          params: { path: { id: id! } },
        }),
      ),
  });
}

function useInvalidateSports() {
  const qc = useQueryClient();
  return () => qc.invalidateQueries({ queryKey: ["sports"] });
}

export function useSaveLeague() {
  const invalidate = useInvalidateSports();
  return useMutation({
    mutationFn: async ({ id, input }: { id?: number; input: LeagueInput }) =>
      id
        ? unwrap(
            await api.PATCH("/sports/leagues/{id}", {
              params: { path: { id } },
              body: input,
            }),
          )
        : unwrap(await api.POST("/sports/leagues", { body: input })),
    onSuccess: invalidate,
  });
}

export function useDeleteLeague() {
  const invalidate = useInvalidateSports();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(
        await api.DELETE("/sports/leagues/{id}", { params: { path: { id } } }),
      ),
    onSuccess: invalidate,
  });
}

export function useRefreshLeague() {
  const invalidate = useInvalidateSports();
  return useMutation({
    mutationFn: async ({ id, force }: { id: number; force?: boolean }) =>
      unwrap(
        await api.POST("/sports/leagues/{id}/refresh", {
          params: { path: { id }, query: { force } },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useParseNames() {
  return useMutation({
    mutationFn: async (body: {
      names?: string[];
      time_zone?: string;
      league_id?: number;
    }) => unwrap(await api.POST("/sports/parse", { body })),
  });
}

// ---- Automatic channels ----

function useInvalidateAuto() {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: ["auto"] });
    void qc.invalidateQueries({ queryKey: ["channels"] });
    void qc.invalidateQueries({ queryKey: ["sports"] });
  };
}

export function useAutoSources() {
  return useQuery({
    queryKey: ["auto", "sources"],
    queryFn: async () => unwrap(await api.GET("/auto/sources")),
  });
}

export function useSaveAutoSource() {
  const invalidate = useInvalidateAuto();
  return useMutation({
    mutationFn: async ({
      id,
      input,
    }: {
      id?: number;
      input: AutoSourceInput;
    }) =>
      id
        ? unwrap(
            await api.PATCH("/auto/sources/{id}", {
              params: { path: { id } },
              body: input,
            }),
          )
        : unwrap(await api.POST("/auto/sources", { body: input })),
    onSuccess: invalidate,
  });
}

export function useDeleteAutoSource() {
  const invalidate = useInvalidateAuto();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(
        await api.DELETE("/auto/sources/{id}", { params: { path: { id } } }),
      ),
    onSuccess: invalidate,
  });
}

export function useAutoPreview(id: number | null, kind?: string) {
  return useQuery({
    queryKey: ["auto", "preview", id, kind ?? ""],
    enabled: id !== null,
    queryFn: async () =>
      unwrap(
        await api.GET("/auto/sources/{id}/preview", {
          params: {
            path: { id: id! },
            query: kind ? { kind: kind as never } : {},
          },
        }),
      ),
  });
}

export function useAutoSettings() {
  return useQuery({
    queryKey: ["auto", "settings"],
    queryFn: async () => unwrap(await api.GET("/auto/settings")),
  });
}

export function useSaveAutoSettings() {
  const invalidate = useInvalidateAuto();
  return useMutation({
    mutationFn: async (input: AutoSettingsInput) =>
      unwrap(await api.PATCH("/auto/settings", { body: input })),
    onSuccess: invalidate,
  });
}

export function useAutoStatus() {
  return useQuery({
    queryKey: ["auto", "status"],
    queryFn: async () => unwrap(await api.GET("/auto/status")),
    refetchInterval: 30_000,
  });
}

export function useRunAuto() {
  const invalidate = useInvalidateAuto();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/auto/run")),
    onSuccess: invalidate,
  });
}

/** useLinkSuggested links every open stream issue to its top suggestion. */
export function useLinkSuggested() {
  const invalidate = useInvalidateAuto();
  return useMutation({
    mutationFn: async (minConfidence: number) =>
      unwrap(
        await api.POST("/auto/issues/link-suggested", {
          body: { min_confidence: minConfidence },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useAutoIssues(kind: string, dismissed: boolean) {
  return useQuery({
    queryKey: ["auto", "issues", kind, dismissed],
    queryFn: async () =>
      unwrap(
        await api.GET("/auto/issues", {
          params: {
            query: {
              ...(kind ? { kind: kind as never } : {}),
              ...(dismissed ? { dismissed } : {}),
            },
          },
        }),
      ),
    refetchInterval: 60_000,
  });
}

export function useDismissIssue() {
  const invalidate = useInvalidateAuto();
  return useMutation({
    mutationFn: async ({ id, dismissed }: { id: number; dismissed: boolean }) =>
      unwrap(
        await api.POST("/auto/issues/{id}/dismiss", {
          params: { path: { id } },
          body: { dismissed },
        }),
      ),
    onSuccess: invalidate,
  });
}

/** useBulkIssues dismisses, restores or marks "not an event" a group of Fix issues at once. */
export function useBulkIssues() {
  const invalidate = useInvalidateAuto();
  return useMutation({
    mutationFn: async ({ ids, action }: { ids: number[]; action: "dismiss" | "restore" | "not_event" }) =>
      unwrap(await api.POST("/auto/issues/bulk", { body: { ids, action } })),
    onSuccess: invalidate,
  });
}

/** useAutoDraftPreview dry-runs unsaved source settings (the Add/Edit form). Nothing is saved. */
export function useAutoDraftPreview(sourceId: number | undefined, input: AutoSourceInput | null, kind?: string) {
  return useQuery({
    queryKey: ["auto", "draft-preview", sourceId ?? 0, input, kind ?? ""],
    enabled: input !== null,
    gcTime: 30_000,
    queryFn: async () =>
      unwrap(
        await api.POST("/auto/sources/preview", {
          params: { query: { ...(sourceId ? { source_id: sourceId } : {}), ...(kind ? { kind: kind as never } : {}) } },
          body: input!,
        }),
      ),
  });
}

export function useSetEventLink() {
  const invalidate = useInvalidateAuto();
  return useMutation({
    mutationFn: async ({
      streamId,
      mode,
      eventId,
    }: {
      streamId: number;
      mode: "auto" | "manual" | "ignored";
      eventId?: number;
    }) =>
      unwrap(
        await api.PUT("/streams/{id}/event-link", {
          params: { path: { id: streamId } },
          body: eventId !== undefined ? { mode, event_id: eventId } : { mode },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useAutoIgnored() {
  return useQuery({
    queryKey: ["auto", "ignored"],
    queryFn: async () => unwrap(await api.GET("/auto/ignored")),
  });
}

export function useRestoreIgnored() {
  const invalidate = useInvalidateAuto();
  return useMutation({
    /** A key restores one; "all" restores every entry; "finished" drops the entries nothing lists any more. */
    mutationFn: async (key: string | "all" | "finished") =>
      unwrap(
        await api.DELETE("/auto/ignored", {
          params: {
            query:
              key === "all"
                ? { all: true }
                : key === "finished"
                  ? { finished: true }
                  : { key },
          },
        }),
      ),
    onSuccess: invalidate,
  });
}

/** createCast registers a cast of a channel or event feed and returns the
 * URL a TV on the local network plays (Chromecast, AirPlay). */
export async function createCast(body: CastRequest): Promise<CastSession> {
  return unwrap(await api.POST("/cast", { body }));
}

/** stopCast ends a cast; its URL stops working. A cast that already ended
 * (404) is fine. */
export async function stopCast(id: number): Promise<void> {
  const res = await api.DELETE("/cast/{id}", { params: { path: { id } } });
  if (!res.response.ok && res.response.status !== 404) unwrap(res);
}

/** getCast reports one of the caller's casts; null once it has ended. */
export async function getCast(id: number): Promise<CastStatus | null> {
  const res = await api.GET("/cast/{id}", { params: { path: { id } } });
  if (res.response.status === 404) return null;
  return unwrap(res);
}

/** useCastTVs lists the TVs the server casts to (saved ones, then any it
 * finds on the network). Loaded only while a cast menu is open. */
export function useCastTVs(enabled: boolean) {
  return useQuery({
    queryKey: ["cast-devices"],
    queryFn: async () => unwrap(await api.GET("/cast/devices")).items,
    enabled,
    staleTime: 30_000,
  });
}

/** useScanCastTVs looks for TVs on the network again. */
export function useScanCastTVs() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.GET("/cast/devices", { params: { query: { refresh: true } } })).items,
    onSuccess: (items) => qc.setQueryData(["cast-devices"], items),
  });
}

/** useAddCastTV saves a TV by its IP address (admins). */
export function useAddCastTV() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { host: string; name?: string }) => unwrap(await api.POST("/cast/devices", { body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["cast-devices"] }),
  });
}

/** useRemoveCastTV forgets a saved TV (admins). */
export function useRemoveCastTV() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) => {
      const res = await api.DELETE("/cast/devices/{id}", { params: { path: { id } } });
      if (!res.response.ok) unwrap(res);
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: ["cast-devices"] }),
  });
}

// ---- Account security and activity ----

/** Security queries of one account: "me", or a user id for admins. */
type Who = "me" | number;

export function useSecurityStatus(who: Who = "me") {
  return useQuery({
    queryKey: ["security", who, "status"],
    queryFn: async () =>
      who === "me"
        ? unwrap(await api.GET("/me/security"))
        : unwrap(await api.GET("/users/{id}/security", { params: { path: { id: who } } })),
  });
}

function useInvalidateSecurity() {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: ["security"] });
    void qc.invalidateQueries({ queryKey: ["auth-status"] });
    void qc.invalidateQueries({ queryKey: ["users"] });
  };
}

export function useBeginTwoFactor() {
  return useMutation({
    mutationFn: async (password: string) =>
      unwrap(await api.POST("/me/2fa/setup", { body: { password } })),
  });
}

export function useEnableTwoFactor() {
  const done = useInvalidateSecurity();
  return useMutation({
    mutationFn: async (code: string) =>
      unwrap(await api.POST("/me/2fa/enable", { body: { code } })),
    onSuccess: done,
  });
}

export function useDisableTwoFactor() {
  const done = useInvalidateSecurity();
  return useMutation({
    mutationFn: async (password: string) =>
      unwrap(await api.POST("/me/2fa/disable", { body: { password } })),
    onSuccess: done,
  });
}

export function useRenewRecoveryCodes() {
  const done = useInvalidateSecurity();
  return useMutation({
    mutationFn: async (password: string) =>
      unwrap(await api.POST("/me/2fa/recovery-codes", { body: { password } })),
    onSuccess: done,
  });
}

export function useResetUserTwoFactor() {
  const done = useInvalidateSecurity();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(await api.DELETE("/users/{id}/2fa", { params: { path: { id } } })),
    onSuccess: done,
  });
}

export function useSessions(who: Who = "me") {
  return useQuery({
    queryKey: ["security", who, "sessions"],
    queryFn: async () =>
      who === "me"
        ? unwrap(await api.GET("/me/sessions"))
        : unwrap(await api.GET("/users/{id}/sessions", { params: { path: { id: who } } })),
    refetchInterval: 60_000,
  });
}

export function useDeleteMySession() {
  const done = useInvalidateSecurity();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(await api.DELETE("/me/sessions/{id}", { params: { path: { id } } })),
    onSuccess: done,
  });
}

/** useRevokeSessions signs out your other devices, or (admins) every
 * device of a user. */
export function useRevokeSessions() {
  const done = useInvalidateSecurity();
  return useMutation({
    mutationFn: async (who: Who) =>
      who === "me"
        ? unwrap(await api.POST("/me/sessions/revoke-others"))
        : unwrap(await api.DELETE("/users/{id}/sessions", { params: { path: { id: who } } })),
    onSuccess: done,
  });
}

export type LogFilter = { userId?: number; ip?: string; action?: string; failed?: boolean };

/** useSecurityLog pages through the sign-in log (newest first). */
export function useSecurityLog(who: Who | "all", filter: LogFilter = {}, limit = 50) {
  return useInfiniteList(["security", who, "log", filter, limit], async (before) => {
    const query = { before, limit, action: filter.action || undefined, failed: filter.failed || undefined };
    if (who === "me") return unwrap(await api.GET("/me/activity/sign-ins", { params: { query } }));
    const user_id = who === "all" ? filter.userId : who;
    return unwrap(await api.GET("/security/log", { params: { query: { ...query, user_id, ip: filter.ip || undefined } } }));
  }, undefined, limit);
}

/** useStreamLog pages through the streaming log (newest first). */
export function useStreamLog(who: Who | "all", userId?: number, limit = 50) {
  return useInfiniteList(
    ["security", who, "streams", userId ?? 0, limit],
    async (before) => {
      if (who === "me") return unwrap(await api.GET("/me/activity/streams", { params: { query: { before, limit } } }));
      const user_id = who === "all" ? userId : who;
      return unwrap(await api.GET("/security/streams", { params: { query: { before, limit, user_id } } }));
    },
    30_000,
    limit,
  );
}

/** useInfiniteList keeps pages of an id-ordered list and loads older ones
 * with more(). */
function useInfiniteList<T extends { id: number }>(
  key: unknown[],
  fetchPage: (before?: number) => Promise<T[]>,
  refetch?: number,
  limit = 50,
) {
  const [pages, setPages] = useState(1);
  const q = useQuery({
    queryKey: [...key, pages],
    queryFn: async () => {
      const out: T[] = [];
      let before: number | undefined;
      for (let i = 0; i < pages; i++) {
        const page = await fetchPage(before);
        out.push(...page);
        const last = page.at(-1);
        if (!last) break;
        before = last.id;
      }
      return out;
    },
    placeholderData: keepPreviousData,
    refetchInterval: refetch,
  });
  // A full last page means there may be more.
  const hasMore = (q.data?.length ?? 0) >= pages * limit;
  return { ...q, more: () => setPages((p) => p + 1), hasMore };
}

export function useDevices(who: Who = "me", days = 30) {
  return useQuery({
    queryKey: ["security", who, "devices", days],
    queryFn: async () =>
      who === "me"
        ? unwrap(await api.GET("/me/devices", { params: { query: { days } } }))
        : unwrap(await api.GET("/users/{id}/devices", { params: { path: { id: who }, query: { days } } })),
    refetchInterval: 60_000,
  });
}

export function useBlocks() {
  return useQuery({
    queryKey: ["security", "all", "blocks"],
    queryFn: async () => unwrap(await api.GET("/security/blocks")),
    refetchInterval: 30_000,
  });
}

export function useUnblock() {
  const done = useInvalidateSecurity();
  return useMutation({
    mutationFn: async (ip: string) =>
      unwrap(await api.DELETE("/security/blocks/{ip}", { params: { path: { ip } } })),
    onSuccess: done,
  });
}

export function useSecuritySettings() {
  return useQuery({
    queryKey: ["security", "all", "settings"],
    queryFn: async () => unwrap(await api.GET("/security/settings")),
  });
}

export function useUpdateSecuritySettings() {
  const done = useInvalidateSecurity();
  return useMutation({
    mutationFn: async (body: { require_admin_2fa?: boolean }) =>
      unwrap(await api.PATCH("/security/settings", { body })),
    onSuccess: done,
  });
}

// ---- Auto-RedZone ----

/** useRedZone lists RedZone channels with their games; it polls faster while one plays. */
export function useRedZone() {
  return useQuery({
    queryKey: ["redzone"],
    refetchInterval: (q) => (q.state.data?.items.some((i) => i.playing) ? 10_000 : 30_000),
    queryFn: async () => unwrap(await api.GET("/redzone")),
  });
}

function useInvalidateRedZone() {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: ["redzone"] });
    void qc.invalidateQueries({ queryKey: ["channels"] });
  };
}

export function useSaveRedZone() {
  const invalidate = useInvalidateRedZone();
  return useMutation({
    mutationFn: async ({ id, input }: { id?: number; input: RedZoneInput }) =>
      id
        ? unwrap(await api.PATCH("/redzone/{id}", { params: { path: { id } }, body: input }))
        : unwrap(await api.POST("/redzone", { body: input })),
    onSuccess: invalidate,
  });
}

export function useDeleteRedZone() {
  const invalidate = useInvalidateRedZone();
  return useMutation({
    mutationFn: async (id: number) => unwrap(await api.DELETE("/redzone/{id}", { params: { path: { id } } })),
    onSuccess: invalidate,
  });
}

/** useLockRedZone keeps a channel on one game (eventId 0 unlocks). */
export function useLockRedZone() {
  const invalidate = useInvalidateRedZone();
  return useMutation({
    mutationFn: async ({ id, eventId }: { id: number; eventId: number }) =>
      eventId
        ? unwrap(await api.PUT("/redzone/{id}/lock", { params: { path: { id } }, body: { event_id: eventId } }))
        : unwrap(await api.DELETE("/redzone/{id}/lock", { params: { path: { id } } })),
    onSuccess: invalidate,
  });
}
