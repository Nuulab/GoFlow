// The console session (pkg/console): mode, whether this browser is signed
// in, and whether a password is configured at all.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '@/lib/api';
import { connection } from '@/lib/connection';
import type { ConsoleSession } from '@/types/api';

export const sessionKey = ['console-session'] as const;

export function useSession() {
  return useQuery({
    queryKey: sessionKey,
    queryFn: () => api.get<ConsoleSession>('/console/api/session'),
    staleTime: 60_000,
    refetchOnWindowFocus: true,
    retry: 1,
  });
}

export function useSignIn() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (password: string) => api.post<ConsoleSession>('/console/api/session', { password }),
    onSuccess: (s) => {
      connection.clearUnauthorized();
      qc.setQueryData(sessionKey, s);
      void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] !== sessionKey[0] });
    },
  });
}

export function useSignOut() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api.del<ConsoleSession>('/console/api/session'),
    onSuccess: (s) => {
      connection.clearUnauthorized();
      qc.clear();
      qc.setQueryData(sessionKey, s);
    },
  });
}
