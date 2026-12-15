import { Route, Routes } from "react-router";
import Layout from "./components/Layout";
import ChannelsPage from "./pages/Channels";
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
        <Route
          path="guide"
          element={<Placeholder title="Guide" milestone="M2" text="XMLTV sources, EPG matching and overrides." />}
        />
        <Route path="system" element={<SystemPage />} />
        <Route path="*" element={<Placeholder title="Not found" text="This page does not exist." />} />
      </Route>
    </Routes>
  );
}
