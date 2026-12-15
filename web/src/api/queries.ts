import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import type {
  BulkAction,
  ChannelInput,
  ProviderInput,
  SyncRuleInput,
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
    throw new ApiError(body?.error?.code ?? "http_" + res.response.status, body?.error?.message ?? res.response.statusText);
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

// ---- Providers ----

export function useProviders() {
  return useQuery({
    queryKey: ["providers"],
    queryFn: async () => unwrap(await api.GET("/providers")),
    // Poll faster while any provider is refreshing.
    refetchInterval: (q) => (q.state.data?.some((p) => p.refreshing) ? 2_000 : 30_000),
  });
}

export function useProviderRefreshes(id: number | null) {
  return useQuery({
    queryKey: ["providers", id, "refreshes"],
    enabled: id !== null,
    queryFn: async () => unwrap(await api.GET("/providers/{id}/refreshes", { params: { path: { id: id! } } })),
  });
}

export function useProviderGroups(id: number | null) {
  return useQuery({
    queryKey: ["providers", id, "groups"],
    enabled: id !== null && id > 0,
    queryFn: async () => unwrap(await api.GET("/providers/{id}/groups", { params: { path: { id: id! } } })),
  });
}

/** useInvalidateCatalog refreshes everything derived from providers. */
function useInvalidateCatalog() {
  const qc = useQueryClient();
  return () => {
    for (const key of ["providers", "streams", "channels", "channel-groups", "sync-rules", "search"]) {
      void qc.invalidateQueries({ queryKey: [key] });
    }
  };
}

export function useSaveProvider() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({ id, input }: { id?: number; input: ProviderInput }) =>
      id
        ? unwrap(await api.PATCH("/providers/{id}", { params: { path: { id } }, body: input }))
        : unwrap(await api.POST("/providers", { body: input })),
    onSuccess: invalidate,
  });
}

export function useDeleteProvider() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async (id: number) => unwrap(await api.DELETE("/providers/{id}", { params: { path: { id } } })),
    onSuccess: invalidate,
  });
}

export function useRefreshProvider() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({ id, force }: { id: number; force?: boolean }) =>
      unwrap(await api.POST("/providers/{id}/refresh", { params: { path: { id }, query: { force } } })),
    onSuccess: invalidate,
  });
}

export function useUploadPlaylist() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({ id, file, force }: { id: number; file: File; force?: boolean }) =>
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
    queryFn: async () => unwrap(await api.GET("/streams", { params: { query } })),
  });
}

export function useSearch(q: string) {
  return useQuery({
    queryKey: ["search", q],
    enabled: q.trim() !== "",
    placeholderData: keepPreviousData,
    queryFn: async () => unwrap(await api.GET("/search", { params: { query: { q, limit: 50 } } })),
  });
}

// ---- Channels and groups ----

export type ChannelQuery = { group_id?: number; ungrouped?: boolean; q?: string; limit?: number; offset?: number };

export function useChannels(query: ChannelQuery) {
  return useQuery({
    queryKey: ["channels", "list", query],
    placeholderData: keepPreviousData,
    queryFn: async () => unwrap(await api.GET("/channels", { params: { query } })),
  });
}

export function useChannel(id: number | null) {
  return useQuery({
    queryKey: ["channels", "one", id],
    enabled: id !== null,
    queryFn: async () => unwrap(await api.GET("/channels/{id}", { params: { path: { id: id! } } })),
  });
}

export function useSaveChannel() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({ id, input }: { id?: number; input: ChannelInput }) =>
      id
        ? unwrap(await api.PATCH("/channels/{id}", { params: { path: { id } }, body: input }))
        : unwrap(await api.POST("/channels", { body: input })),
    onSuccess: invalidate,
  });
}

export function useSetChannelStreams() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async ({ id, streamIds }: { id: number; streamIds: number[] }) =>
      unwrap(await api.PUT("/channels/{id}/streams", { params: { path: { id } }, body: { stream_ids: streamIds } })),
    onSuccess: invalidate,
  });
}

export function useDeleteChannel() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async (id: number) => unwrap(await api.DELETE("/channels/{id}", { params: { path: { id } } })),
    onSuccess: invalidate,
  });
}

export function useBulkChannels() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async (body: BulkAction) => unwrap(await api.POST("/channels/bulk", { body })),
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
        ? unwrap(await api.PATCH("/channel-groups/{id}", { params: { path: { id } }, body: { name } }))
        : unwrap(await api.POST("/channel-groups", { body: { name } })),
    onSuccess: invalidate,
  });
}

export function useDeleteGroup() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async (id: number) => unwrap(await api.DELETE("/channel-groups/{id}", { params: { path: { id } } })),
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
        ? unwrap(await api.PATCH("/sync-rules/{id}", { params: { path: { id } }, body: input }))
        : unwrap(await api.POST("/sync-rules", { body: input })),
    onSuccess: invalidate,
  });
}

export function useDeleteRule() {
  const invalidate = useInvalidateCatalog();
  return useMutation({
    mutationFn: async (id: number) => unwrap(await api.DELETE("/sync-rules/{id}", { params: { path: { id } } })),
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

export function useRulePreview(input: SyncRuleInput & { rule_id?: number }, enabled: boolean) {
  return useQuery({
    queryKey: ["sync-rules", "preview", input],
    enabled,
    placeholderData: keepPreviousData,
    retry: false,
    queryFn: async () => unwrap(await api.POST("/sync-rules/preview", { body: input })),
  });
}
