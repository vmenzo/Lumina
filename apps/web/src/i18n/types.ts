// Type helpers shared by the dictionaries and the runtime. No runtime code here.

export type PluralCategory = 'zero' | 'one' | 'two' | 'few' | 'many' | 'other';

/** A message that varies by count, selected with Intl.PluralRules. `other` is required. */
export type PluralMessage = Partial<Record<PluralCategory, string>> & { other: string };

export type MessageParams = Record<string, string | number>;

type IsPlural<T> = T extends { other: string }
  ? Exclude<keyof T, PluralCategory> extends never
    ? true
    : false
  : false;

/** Turns the zh-CN literal shape into the contract every other locale must satisfy. */
export type Widen<T> = {
  [K in keyof T]: T[K] extends string ? string : IsPlural<T[K]> extends true ? PluralMessage : Widen<T[K]>;
};

/** Dotted paths to every message ("gallery.title"); plural objects count as one message. */
export type KeyPaths<T> = {
  [K in keyof T & string]: T[K] extends string
    ? K
    : IsPlural<T[K]> extends true
      ? K
      : T[K] extends object
        ? `${K}.${KeyPaths<T[K]>}`
        : never;
}[keyof T & string];
