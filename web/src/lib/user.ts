import { createContext, useContext } from "react";
import type { User } from "../api/types";

/** UserContext holds the signed-in user; the app only renders once known. */
export const UserContext = createContext<User | null>(null);

/** useUser returns the signed-in user. */
export function useUser(): User {
  const u = useContext(UserContext);
  if (!u) throw new Error("useUser outside the signed-in app");
  return u;
}
