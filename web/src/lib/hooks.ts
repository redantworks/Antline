import { useCallback, useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";

export function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : "Something went wrong";
}

/** Loads data when `key` changes. Stale answers are dropped. A null key loads nothing. */
export function useLoad<T>(
  key: string | null,
  load: () => Promise<T>,
): {
  data: T | null;
  error: string | null;
  reload: () => Promise<void>;
  setData: Dispatch<SetStateAction<T | null>>;
} {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const loadRef = useRef(load);
  loadRef.current = load;
  const latest = useRef(0);

  const reload = useCallback(async () => {
    const id = ++latest.current;
    if (key === null) return;
    try {
      const value = await loadRef.current();
      if (id !== latest.current) return;
      setData(value);
      setError(null);
    } catch (err) {
      if (id === latest.current) setError(errorMessage(err));
    }
  }, [key]);

  useEffect(() => {
    setData(null);
    setError(null);
    void reload();
  }, [reload]);

  return { data, error, reload, setData };
}

/** Runs a user action, tracking progress and the error to show. */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const run = useCallback(async (fn: () => Promise<unknown>): Promise<boolean> => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      return true;
    } catch (err) {
      setError(errorMessage(err));
      return false;
    } finally {
      setBusy(false);
    }
  }, []);
  return { busy, error, run };
}
