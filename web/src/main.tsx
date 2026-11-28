import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { ApiProvider } from "@/api/context";
import { createFixtureApi, viewerKeyFromSearch } from "@/api/fixtures";
import { createHttpApi } from "@/api/http";
import { fixtureMode } from "@/api/mode";
import { router } from "@/router";
import "@/styles/index.css";

// The REST client talks to the same origin (`pgairlock serve`). The fixtures Api is only for the
// static preview and screenshots (VITE_PGAIRLOCK_FIXTURES=1).
const api = fixtureMode ? createFixtureApi(viewerKeyFromSearch(window.location.search)) : createHttpApi();
const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ApiProvider api={api}>
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </ApiProvider>
  </StrictMode>,
);
