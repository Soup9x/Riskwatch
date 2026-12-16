import { useEffect, useState } from "react";

/** useMinute is the current time, updated every minute so "live" and countdowns stay current. */
export function useMinute(): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const t = setInterval(() => setNow(new Date()), 60_000);
    return () => clearInterval(t);
  }, []);
  return now;
}
