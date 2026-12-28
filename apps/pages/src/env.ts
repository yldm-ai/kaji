export interface Env {
  DB: D1Database;
  CONTENT: R2Bucket;
  /** OPERATOR_KEY is the bearer key of the one who runs the server. */
  OPERATOR_KEY?: string;
  /** HASH_KEY goes into the hashes of passcodes and of visitors' addresses, so that the database alone gives neither away. */
  HASH_KEY?: string;
  MAX_PAGES: number;
  MAX_BYTES: number;
  UPLOADS_PER_HOUR: number;
  MAX_PAGE_BYTES: number;
  MAX_DAYS: number;
}

export const HOUR = 3600;
export const DAY = 24 * HOUR;

/** now is the time in whole seconds, as the database keeps it. */
export const now = (): number => Math.floor(Date.now() / 1000);
