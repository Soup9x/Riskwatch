import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter } from "react-router";
import App from "./App";
import { ApiError } from "./api/queries";
import "./index.css";
import { registerServiceWorker } from "./lib/push";
import { applyTheme, savedTheme } from "./lib/theme";

// A 401 anywhere means the session ended: re-check sign-in status, which
// shows the sign-in page.
const onError = (err: unknown) => {
  if (err instanceof ApiError && err.code === "unauthorized") {
    void queryClient.invalidateQueries({ queryKey: ["auth-status"] });
  }
};

const queryClient: QueryClient = new QueryClient({
  queryCache: new QueryCache({ onError }),
  mutationCache: new MutationCache({ onError }),
  defaultOptions: {
    queries: {
      staleTime: 10_000,
      retry: (count, err) => !(err instanceof ApiError && (err.code === "unauthorized" || err.code === "forbidden")) && count < 1,
      refetchOnWindowFocus: false,
    },
  },
});

// Favicon and browser bar in the chosen theme's colours.
applyTheme(savedTheme());

// Shows push notifications (game reminders, alerts); it caches nothing.
registerServiceWorker();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <App />
      </BrowserRouter>
    </QueryClientProvider>
  </StrictMode>,
);
