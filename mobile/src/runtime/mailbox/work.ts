const pending = new Map<string, Promise<unknown>>();
/** Foreground, background and unpair share a per-machine queue in this JS runtime. */
export function mailboxWork<T>(machine: string, operation: () => Promise<T>): Promise<T> {
  const next = (pending.get(machine) ?? Promise.resolve()).catch(() => {}).then(operation);
  pending.set(machine, next);
  void next.finally(() => { if (pending.get(machine) === next) pending.delete(machine); }).catch(() => {});
  return next;
}
