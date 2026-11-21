import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type User = components["schemas"]["User"];
export type UserFields = components["schemas"]["UserFields"];
export type UserUpdate = components["schemas"]["UserUpdate"];
export type Issued = components["schemas"]["Issued"];
export type SecretLink = components["schemas"]["Link"];

const USERS = ["school", "users"] as const;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** Settings → Users: every user the admin may see (pages of 200 followed to the end; a school has tens). */
export function useUsers() {
  return useQuery({
    queryKey: USERS,
    queryFn: async () => {
      const all: User[] = [];
      let after = 0;
      for (;;) {
        const { data, error, response } = await api.GET("/api/school/users", {
          params: { query: { after, limit: 200 } },
        });
        if (error || !data) fail(response.status, error?.message, "Could not load users.");
        all.push(...(data.items ?? []));
        if (data.next == null) return all;
        after = data.next;
      }
    },
  });
}

/** Add a user; the result carries the one-time link or PIN to show once. */
export function useCreateUser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: UserFields) => {
      const { data, error, response } = await api.POST("/api/school/users", { body });
      if (error || !data) fail(response.status, error?.message, "Could not add the user.");
      return data;
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: USERS }),
  });
}

export function useUpdateUser(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: UserUpdate) => {
      const { data, error, response } = await api.PATCH("/api/school/users/{id}", {
        params: { path: { id } },
        body,
      });
      if (error || !data) fail(response.status, error?.message, "Could not save the user.");
      return data;
    },
    // A 409 (changed meanwhile) also reloads, so the next try starts from the current version.
    onSettled: () => qc.invalidateQueries({ queryKey: USERS }),
  });
}

export function useNewPasswordLink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      const { data, error, response } = await api.POST("/api/school/users/{id}/password-link", {
        params: { path: { id } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not issue a link.");
      return data;
    },
    onSettled: () => qc.invalidateQueries({ queryKey: USERS }),
  });
}

export function useResetPIN() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      const { data, error, response } = await api.POST("/api/school/users/{id}/pin", {
        params: { path: { id } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not reset the PIN.");
      return data;
    },
    onSettled: () => qc.invalidateQueries({ queryKey: USERS }),
  });
}
