// Whether this node had quorum at the latest authenticated answer (web run
// W1, D7): skep-api sets Skep-Quorum: none on every answer to an
// authenticated request while its node has no quorum. The app shell shows
// the no-quorum banner while the latest such answer carried the header; the
// first answer without it clears the banner.

import { useSyncExternalStore } from "react";

import { listen } from "@/api/client";

let none = false;
const subscribers = new Set<() => void>();

function set(next: boolean) {
  if (next === none) return;
  none = next;
  for (const fn of subscribers) fn();
}

/** Starts listening to the API client. Returns a function that stops. */
export function connectQuorum(): () => void {
  return listen({ onQuorum: set });
}

function subscribe(fn: () => void) {
  subscribers.add(fn);
  return () => {
    subscribers.delete(fn);
  };
}

/** True while the latest authenticated answer said the node has no quorum. */
export function useNoQuorum(): boolean {
  return useSyncExternalStore(subscribe, () => none, () => false);
}

/**
 * Forgets what the last session saw: called at login and logout, so that a
 * new session starts without the banner until its first answer says so.
 */
export function resetQuorum() {
  set(false);
}
