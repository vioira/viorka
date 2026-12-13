// One instance per authenticated layout. Only successful reads renew the TTL.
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
    if (!entry || Date.now() - entry.saved >= Math.min(maxAge, this.ttl)) return;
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

  clear() {
    this.revision++;
    this.entries.clear();
  }
}
