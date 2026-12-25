import { useQuery } from '@tanstack/react-query';

import { apiClient, type Me } from './api';

/**
 * useMe is the signed-in caller and what to offer them.
 *
 * Until the answer arrives, or if it never does, `can` says yes. A control that
 * turns out to be refused explains itself; one that is missing does not, and
 * hiding it was never what enforced anything.
 */
export function useMe() {
  const { data: me } = useQuery({
    queryKey: ['me'],
    queryFn: () => apiClient.getMe(),
    staleTime: 5 * 60 * 1000,
    retry: false,
  });
  return {
    me,
    can: (permission: keyof Me['permissions']) => me?.permissions[permission] ?? true,
  };
}
