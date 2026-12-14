import { Route, Routes } from "react-router";
import Layout from "./components/Layout";
import Placeholder from "./pages/Placeholder";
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
        <Route
          path="channels"
          element={
            <Placeholder title="Channels" milestone="M1" text="Providers, channel groups, rules and numbering." />
          }
        />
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
