import { createRootRoute, createRoute, createRouter, Outlet, redirect } from "@tanstack/react-router";
import { Layout } from "@/components/Layout";
import { LoginPage } from "@/routes/LoginPage";
import { ChangeListPage } from "@/routes/ChangeListPage";
import { ChangeDetailPage } from "@/routes/ChangeDetailPage";
import { EditChangePage, NewChangePage } from "@/routes/NewChangePage";
import { ProjectPage, ProjectsPage } from "@/routes/ProjectPage";
import { viewerKeyFromSearch } from "@/api/fixtures";
import { basepath } from "@/api/mode";

interface RootSearch {
  as?: string;
}

const rootRoute = createRootRoute({
  validateSearch: (s: Record<string, unknown>): RootSearch => (typeof s.as === "string" ? { as: s.as } : {}),
  component: () => <Outlet />,
});

const indexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/",
  beforeLoad: () => {
    throw redirect({ to: "/changes", search: (prev) => prev });
  },
});

const loginRoute = createRoute({ getParentRoute: () => rootRoute, path: "/login", component: LoginPage });

const appRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "app",
  component: () => (
    <Layout viewerKey={viewerKeyFromSearch(window.location.search)}>
      <Outlet />
    </Layout>
  ),
});

const changesRoute = createRoute({ getParentRoute: () => appRoute, path: "/changes", component: ChangeListPage });

const changeRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/changes/$id",
  component: function ChangeRoute() {
    const { id } = changeRoute.useParams();
    return <ChangeDetailPage id={id} />;
  },
});

const editChangeRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/changes/$id/edit",
  component: function EditChangeRoute() {
    const { id } = editChangeRoute.useParams();
    return <EditChangePage id={id} />;
  },
});

const projectsRoute = createRoute({ getParentRoute: () => appRoute, path: "/projects", component: ProjectsPage });

const projectRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/projects/$projectId",
  component: function ProjectRoute() {
    const { projectId } = projectRoute.useParams();
    return <ProjectPage projectId={projectId} />;
  },
});

const newChangeRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/projects/$projectId/changes/new",
  component: function NewChangeRoute() {
    const { projectId } = newChangeRoute.useParams();
    return <NewChangePage projectId={projectId} />;
  },
});

const routeTree = rootRoute.addChildren([
  indexRoute,
  loginRoute,
  appRoute.addChildren([changesRoute, changeRoute, editChangeRoute, projectsRoute, projectRoute, newChangeRoute]),
]);

export const router = createRouter({ routeTree, basepath });

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
