import { Route, Routes } from "react-router";
import Layout from "./components/Layout";
import ChannelsPage from "./pages/Channels";
import GuidePage from "./pages/Guide";
import GuideMatchingPage from "./pages/GuideMatching";
import GuideSourcesPage from "./pages/GuideSources";
import Placeholder from "./pages/Placeholder";
import ProvidersPage from "./pages/Providers";
import RulesPage from "./pages/Rules";
import SearchPage from "./pages/Search";
import SystemPage from "./pages/System";

export default function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route
          index
          element={
            <Placeholder
              title="Live Events"
              milestone="M6"
              text="Live now, starting soon and today's timeline for the sports you follow."
            />
          }
        />
        <Route path="search" element={<SearchPage />} />
        <Route path="channels" element={<ChannelsPage />} />
        <Route path="channels/rules" element={<RulesPage />} />
        <Route path="providers" element={<ProvidersPage />} />
        <Route path="guide" element={<GuidePage />} />
        <Route path="guide/sources" element={<GuideSourcesPage />} />
        <Route path="guide/matching" element={<GuideMatchingPage />} />
        <Route path="system" element={<SystemPage />} />
        <Route path="*" element={<Placeholder title="Not found" text="This page does not exist." />} />
      </Route>
    </Routes>
  );
}
