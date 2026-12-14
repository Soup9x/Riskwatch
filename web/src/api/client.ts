import createClient from "openapi-fetch";
import type { paths } from "./schema";

/** Typed client for /api/v1, generated from api/openapi.yaml. */
export const api = createClient<paths>({ baseUrl: "/api/v1" });
