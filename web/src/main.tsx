import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { ApiProvider } from "@/api/context";
import { createFixtureApi, viewerKeyFromSearch } from "@/api/fixtures";
import { router } from "@/router";
import "@/styles/index.css";

// No server yet: the console runs on the fixtures Api. Replace with the REST client when it exists.
const api = createFixtureApi(viewerKeyFromSearch(window.location.search));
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
