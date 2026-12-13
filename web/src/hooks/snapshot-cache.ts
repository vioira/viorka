// Reads promote LRU entries but never extend their absolute lifetime.
export class SnapshotCache<T> {
  private readonly entries = new Map<string, { value: T; saved: number }>();
  private revision = 0;

  constructor(
    private readonly capacity: number,
    private readonly ttl: number,
  ) {}

  get version() {
    return this.revision;
  }

  read(key: string, maxAge = this.ttl) {
    const entry = this.entries.get(key);
    if (!entry) return;
    const age = Date.now() - entry.saved;
    if (age < 0 || age >= this.ttl) {
      this.entries.delete(key);
      return;
    }
    if (age >= maxAge) return;
    this.entries.delete(key);
    this.entries.set(key, entry);
    return entry.value;
  }

  write(key: string, value: T, version: number) {
    if (version !== this.revision) return;
    this.entries.delete(key);
    this.entries.set(key, { value, saved: Date.now() });
    if (this.entries.size > this.capacity) {
      const first = this.entries.keys().next();
      if (!first.done) this.entries.delete(first.value);
    }
  }

  update(key: string, patch: (value: T) => T) {
    const entry = this.entries.get(key);
    if (entry && this.read(key) !== undefined) entry.value = patch(entry.value);
  }

  remove(key: string) {
    this.entries.delete(key);
  }

  clear() {
    this.revision++;
    this.entries.clear();
  }
}

// Project scalar fields only. Nested objects must have their own allowlist.
export function pick<T, K extends keyof T>(source: T, ...fields: K[]): Pick<T, K> {
  const result = {} as Pick<T, K>;
  for (const key of fields) {
    const value = source[key];
    if (value === null || ['number', 'string', 'boolean'].includes(typeof value))
      result[key] = value;
  }
  return result;
}
