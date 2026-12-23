/**
 * Where a client keeps the few small values that live on the device: label
 * colours before the server answers, the recent searches.
 *
 * The two methods are `localStorage`'s, so the web app passes that object
 * itself. The mobile app passes an adapter over its own store, one PER ACCOUNT
 * (server + sign-in + `accountId`): the keys in this package are constants, and
 * one phone holds several accounts.
 *
 * Every reader and writer here treats a missing or throwing store as an empty
 * one: a browser in private mode has no storage, and nothing kept this way is
 * worth failing a render for.
 */
export interface KeyValueStore {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}
