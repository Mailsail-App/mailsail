import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";

import { api, type Session } from "./api";

export const sessionKey = ["session"] as const;

export function useSession() {
  return useQuery({ queryKey: sessionKey, queryFn: () => api<Session>("GET", "/session"), staleTime: 60_000, retry: 1 });
}

/** Stores the session returned by a sign-in and drops every other cached query. */
export function useAcceptSession() {
  const client = useQueryClient();
  return (session: Session) => {
    client.setQueryData(sessionKey, session);
    dropUserData(client);
  };
}

/** Forgets everything cached for the previous user, keeping the session query that the app is watching. */
export function dropUserData(client: QueryClient) {
  client.removeQueries({ predicate: (q) => q.queryKey[0] !== sessionKey[0] });
}
