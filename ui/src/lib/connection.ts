// Tracks whether the console can reach the server, for the connection pill
// and the "server unreachable" banner.
import { useSyncExternalStore } from 'react';

export type ConnectionState = 'live' | 'reconnecting' | 'offline' | 'paused';

interface Snapshot {
  state: ConnectionState;
  lastOkAt: number | null;
  failures: number;
  unauthorized: number;
}

type Listener = () => void;

class ConnectionStore {
  private snap: Snapshot = { state: 'live', lastOkAt: null, failures: 0, unauthorized: 0 };
  private listeners = new Set<Listener>();
  private paused = false;

  subscribe = (l: Listener) => {
    this.listeners.add(l);
    return () => this.listeners.delete(l);
  };

  get = () => this.snap;

  private set(next: Partial<Snapshot>) {
    this.snap = { ...this.snap, ...next };
    this.listeners.forEach((l) => l());
  }

  reportSuccess() {
    if (this.snap.state === 'live' && this.snap.failures === 0 && this.snap.lastOkAt && Date.now() - this.snap.lastOkAt < 1000) return;
    this.set({ state: this.paused ? 'paused' : 'live', lastOkAt: Date.now(), failures: 0 });
  }

  reportFailure() {
    const failures = this.snap.failures + 1;
    this.set({ failures, state: failures >= 3 ? 'offline' : 'reconnecting' });
  }

  reportUnauthorized() {
    this.set({ unauthorized: this.snap.unauthorized + 1 });
  }

  clearUnauthorized() {
    if (this.snap.unauthorized) this.set({ unauthorized: 0 });
  }

  setPaused(paused: boolean) {
    this.paused = paused;
    this.set({ state: paused ? 'paused' : this.snap.failures >= 3 ? 'offline' : 'live' });
  }

  isPaused() {
    return this.paused;
  }

  reset() {
    this.paused = false;
    this.snap = { state: 'live', lastOkAt: null, failures: 0, unauthorized: 0 };
    this.listeners.forEach((l) => l());
  }
}

export const connection = new ConnectionStore();

export function useConnection(): Snapshot {
  return useSyncExternalStore(connection.subscribe, connection.get, connection.get);
}
