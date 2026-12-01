// Locale-independent i18n runtime: dictionaries, lookup, interpolation, plurals
// and Intl formatters. No React here, so lib/ code can import it too.
import zhCN, { type Messages } from './zh-CN';
import en from './en';
import type { KeyPaths, MessageParams, PluralMessage } from './types';

export const LOCALES = ['zh-CN', 'en'] as const;
export type Locale = (typeof LOCALES)[number];
export const DEFAULT_LOCALE: Locale = 'zh-CN';
export const LOCALE_STORAGE_KEY = 'lumina_locale';

export type MessageKey = KeyPaths<Messages>;
export type TFunction = (key: MessageKey, params?: MessageParams) => string;

const dictionaries: Record<Locale, Messages> = { 'zh-CN': zhCN, en };

export function isLocale(value: unknown): value is Locale {
  return typeof value === 'string' && (LOCALES as readonly string[]).includes(value);
}

/** Saved preference → browser language (zh* → zh-CN, anything else → en) → default. */
export function detectLocale(): Locale {
  if (typeof window === 'undefined') return DEFAULT_LOCALE;
  try {
    const saved = localStorage.getItem(LOCALE_STORAGE_KEY);
    if (isLocale(saved)) return saved;
  } catch {}
  const nav = typeof navigator !== 'undefined' ? navigator.language : '';
  if (!nav) return DEFAULT_LOCALE;
  return nav.toLowerCase().startsWith('zh') ? 'zh-CN' : 'en';
}

/**
 * Server-side locale detection from an Accept-Language header value:
 * first language tag starting with zh -> zh-CN, anything else -> en.
 * Mirrors detectLocale()'s browser-language rule, minus the saved
 * preference (which the server cannot see) - the client corrects the
 * title/description right after hydration if they disagree.
 */
export function detectLocaleFromHeader(acceptLanguage: string | null | undefined): Locale {
  if (!acceptLanguage) return DEFAULT_LOCALE;
  const first = acceptLanguage.split(',')[0]?.trim().toLowerCase() ?? '';
  if (!first) return DEFAULT_LOCALE;
  return first.startsWith('zh') ? 'zh-CN' : 'en';
}

export function saveLocale(locale: Locale): void {
  try {
    localStorage.setItem(LOCALE_STORAGE_KEY, locale);
  } catch {}
}

// The active locale for non-React callers (lib/ helpers, toasts built outside
// render). I18nProvider keeps it in sync.
let currentLocale: Locale = DEFAULT_LOCALE;
export const getLocale = (): Locale => currentLocale;
export function setCurrentLocale(locale: Locale): void {
  currentLocale = locale;
}

function lookup(dict: Messages, key: string): string | PluralMessage | undefined {
  let node: unknown = dict;
  for (const part of key.split('.')) {
    if (node == null || typeof node !== 'object') return undefined;
    node = (node as Record<string, unknown>)[part];
  }
  return typeof node === 'string' || (node && typeof node === 'object') ? (node as string | PluralMessage) : undefined;
}

const pluralRulesCache = new Map<Locale, Intl.PluralRules>();
function pluralCategory(locale: Locale, count: number) {
  let rules = pluralRulesCache.get(locale);
  if (!rules) {
    rules = new Intl.PluralRules(locale);
    pluralRulesCache.set(locale, rules);
  }
  return rules.select(count);
}

/** Replaces `{name}` placeholders; unknown placeholders are left untouched. */
export function interpolate(message: string, params?: MessageParams): string {
  if (!params) return message;
  return message.replace(/\{(\w+)\}/g, (match, name: string) =>
    Object.prototype.hasOwnProperty.call(params, name) ? String(params[name]) : match,
  );
}

export function translate(locale: Locale, key: MessageKey, params?: MessageParams): string {
  const entry = lookup(dictionaries[locale], key) ?? lookup(dictionaries[DEFAULT_LOCALE], key);
  if (entry === undefined) return key;
  if (typeof entry === 'string') return interpolate(entry, params);
  const count = Number(params?.count ?? 0);
  const form = entry[pluralCategory(locale, count)] ?? entry.other;
  return interpolate(form, params);
}

/** Non-hook accessor for code outside React components. Components should use useT(). */
export const t: TFunction = (key, params) => translate(currentLocale, key, params);

// ---------- Formatting ----------

type DateInput = string | number | Date;
const toDate = (value: DateInput) => (value instanceof Date ? value : new Date(value));

export interface Formatters {
  /** Date + time, e.g. "2024/5/1 14:03:22" / "5/1/2024, 2:03:22 PM". */
  dateTime: (value: DateInput, options?: Intl.DateTimeFormatOptions) => string;
  /** Date only. */
  date: (value: DateInput, options?: Intl.DateTimeFormatOptions) => string;
  /** Time only. */
  time: (value: DateInput, options?: Intl.DateTimeFormatOptions) => string;
  number: (value: number, options?: Intl.NumberFormatOptions) => string;
  /** "3 分钟前" / "3 minutes ago", falling back to a date after ~30 days. */
  relative: (value: DateInput) => string;
}

const RELATIVE_STEPS: [Intl.RelativeTimeFormatUnit, number][] = [
  ['second', 60],
  ['minute', 60],
  ['hour', 24],
  ['day', 30],
];

export function createFormatters(locale: Locale): Formatters {
  return {
    dateTime: (value, options) => toDate(value).toLocaleString(locale, options),
    date: (value, options) => toDate(value).toLocaleDateString(locale, options),
    time: (value, options) => toDate(value).toLocaleTimeString(locale, options),
    number: (value, options) => new Intl.NumberFormat(locale, options).format(value),
    relative: (value) => {
      const date = toDate(value);
      let delta = (date.getTime() - Date.now()) / 1000;
      const rtf = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' });
      for (const [unit, size] of RELATIVE_STEPS) {
        if (Math.abs(delta) < size) return rtf.format(Math.round(delta), unit);
        delta /= size;
      }
      return date.toLocaleDateString(locale);
    },
  };
}

/** Formatters bound to the current locale, for non-React code. */
export const fmt: Formatters = {
  dateTime: (v, o) => createFormatters(currentLocale).dateTime(v, o),
  date: (v, o) => createFormatters(currentLocale).date(v, o),
  time: (v, o) => createFormatters(currentLocale).time(v, o),
  number: (v, o) => createFormatters(currentLocale).number(v, o),
  relative: (v) => createFormatters(currentLocale).relative(v),
};
