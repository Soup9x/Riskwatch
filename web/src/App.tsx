import type { ReactNode } from "react";
import { Route, Routes } from "react-router";
import { useAuthStatus } from "./api/queries";
import Layout from "./components/Layout";
import { ErrorText } from "./components/ui";
import { UserContext, useUser } from "./lib/user";
import AccountPage from "./pages/Account";
import ChannelsPage from "./pages/Channels";
import DashboardPage from "./pages/Dashboard";
import GuidePage from "./pages/Guide";
import GuideMatchingPage from "./pages/GuideMatching";
import GuideSourcesPage from "./pages/GuideSources";
import NotificationsPage from "./pages/Notifications";
import LeaguesPage from "./pages/Leagues";
import SignIn from "./pages/Login";
import Placeholder from "./pages/Placeholder";
import ProvidersPage from "./pages/Providers";
import RulesPage from "./pages/Rules";
import SearchPage from "./pages/Search";
import SportsPage from "./pages/Sports";
import RedZonePage from "./pages/RedZone";
import SystemPage from "./pages/System";
import StreamHealthPage from "./pages/StreamHealth";
import ApiDocsPage from "./pages/ApiDocs";
import UsersPage from "./pages/Users";
import SecurityPage from "./pages/Security";
import WatchPage, { StreamWatchPage } from "./pages/Watch";
import AutoChannelsPage from "./pages/AutoChannels";
import EmbedPage from "./pages/Embed";
import FixPage from "./pages/Fix";
import HomePage from "./pages/Home";
import TeamsPage from "./pages/Teams";
import CalendarPage from "./pages/Calendar";
import UpdatesPage from "./pages/Updates";
import PairPage from "./pages/Pair";

export default function App() {
  // Player-only pages for a frame on another site (RISKWATCH_EMBED_ORIGINS).
  return (
    <Routes>
      <Route path="embed/watch/:id" element={<EmbedPage kind="channel" />} />
      <Route path="embed/watch/stream/:id" element={<EmbedPage kind="stream" />} />
      <Route path="*" element={<MainApp />} />
    </Routes>
  );
}

function MainApp() {
  const status = useAuthStatus();
  if (status.isPending) return <div className="p-8 text-sm text-muted">Loading…</div>;
  if (status.isError) {
    return (
      <div className="p-8">
        <ErrorText error={status.error} />
      </div>
    );
  }
  if (status.data.setup_required) return <SignIn setup />;
  if (!status.data.user) return <SignIn setup={false} />;
  return (
    <UserContext value={status.data.user}>
      <AppRoutes />
    </UserContext>
  );
}

/** AdminOnly hides admin pages from viewers. */
function AdminOnly({ children }: { children: ReactNode }) {
  const user = useUser();
  if (user.role !== "admin") return <Placeholder title="Admins only" text="Ask an admin if you need access to this page." />;
  return children;
}

function AppRoutes() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<HomePage />} />
        <Route path="teams" element={<TeamsPage />} />
        <Route path="calendar" element={<CalendarPage />} />
        <Route path="search" element={<SearchPage />} />
        <Route path="guide" element={<GuidePage />} />
        <Route path="sports" element={<SportsPage />} />
        <Route path="redzone" element={<RedZonePage />} />
        <Route path="sports/leagues" element={<AdminOnly><LeaguesPage /></AdminOnly>} />
        <Route path="watch/:id" element={<WatchPage />} />
        <Route path="watch/stream/:id" element={<StreamWatchPage />} />
        <Route path="account" element={<AccountPage />} />
        <Route path="pair" element={<PairPage />} />
        <Route path="account/security" element={<AccountPage tab="security" />} />
        <Route path="account/activity" element={<AccountPage tab="activity" />} />
        <Route path="security" element={<AdminOnly><SecurityPage /></AdminOnly>} />
        <Route path="dashboard" element={<AdminOnly><DashboardPage /></AdminOnly>} />
        <Route path="stream-health" element={<AdminOnly><StreamHealthPage /></AdminOnly>} />
        <Route path="channels" element={<AdminOnly><ChannelsPage /></AdminOnly>} />
        <Route path="auto" element={<AdminOnly><AutoChannelsPage /></AdminOnly>} />
        <Route path="fix" element={<AdminOnly><FixPage /></AdminOnly>} />
        <Route path="channels/rules" element={<AdminOnly><RulesPage /></AdminOnly>} />
        <Route path="providers" element={<AdminOnly><ProvidersPage /></AdminOnly>} />
        <Route path="guide/sources" element={<AdminOnly><GuideSourcesPage /></AdminOnly>} />
        <Route path="guide/matching" element={<AdminOnly><GuideMatchingPage /></AdminOnly>} />
        <Route path="users" element={<AdminOnly><UsersPage /></AdminOnly>} />
        <Route path="notifications" element={<AdminOnly><NotificationsPage /></AdminOnly>} />
        <Route path="system" element={<AdminOnly><SystemPage /></AdminOnly>} />
        <Route path="system/updates" element={<AdminOnly><UpdatesPage /></AdminOnly>} />
        <Route path="api-docs" element={<ApiDocsPage />} />
        <Route path="*" element={<Placeholder title="Not found" text="This page does not exist." />} />
      </Route>
    </Routes>
  );
}
