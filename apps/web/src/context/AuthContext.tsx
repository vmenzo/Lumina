'use client';

import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { api, getToken, setToken } from '@/lib/api';
import type { RolePolicy, User } from '@/types';

interface AuthCtx {
  user: User | null;
  policy: RolePolicy | null;
  loading: boolean;
  refresh: () => Promise<void>;
  setSession: (token: string, user: User) => Promise<void>;
  logout: () => Promise<void>;
}

const AuthContext = createContext<AuthCtx>({
  user: null,
  policy: null,
  loading: true,
  refresh: async () => {},
  setSession: async () => {},
  logout: async () => {},
});

export const AuthProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [user, setUser] = useState<User | null>(null);
  const [policy, setPolicy] = useState<RolePolicy | null>(null);
  const [loading, setLoading] = useState(true);

  const refresh = useCallback(async () => {
    let tok = getToken();
    if (!tok) {
      // Attempt silent session recovery via HttpOnly refresh cookie
      try {
        const refreshed = await api.refreshSession();
        if (refreshed?.token) {
          setToken(refreshed.token);
          tok = refreshed.token;
        }
      } catch {
        // Not logged in
      }
    }
    if (!tok) {
      setUser(null);
      setPolicy(null);
      setLoading(false);
      return;
    }
    try {
      const res = await api.me();
      setUser(res.user);
      setPolicy(res.policy);
    } catch (e) {
      // Only a 401 means the session is actually dead (request() already
      // tried one silent refresh first). A transient failure — network
      // blip, 502/503, timeout — used to wipe the token and log the user
      // out right after a successful login; keep the session instead and
      // let the next refresh retry.
      const status = (e as { status?: number })?.status;
      if (status === 401) {
        setToken(null);
        setUser(null);
        setPolicy(null);
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    refresh();
  }, [refresh]);

  const setSession = useCallback(
    async (token: string, u: User) => {
      setToken(token);
      setUser(u);
      await refresh();
    },
    [refresh]
  );

  const logout = useCallback(async () => {
    try {
      await api.logout();
    } catch {
      // ignore
    }
    setToken(null);
    setUser(null);
    setPolicy(null);
  }, []);

  const value = useMemo(
    () => ({ user, policy, loading, refresh, setSession, logout }),
    [user, policy, loading, refresh, setSession, logout]
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
};

export const useAuth = () => useContext(AuthContext);
