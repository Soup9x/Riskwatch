import { useQuery } from "@tanstack/react-query";
import { api } from "./client";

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
    queryFn: async () => {
      const { data, error } = await api.GET("/system/info");
      if (error || !data) throw new Error("failed to load system info");
      return data;
    },
  });
}
