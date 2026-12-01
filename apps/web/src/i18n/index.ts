/**
 * Lumina i18n — a tiny typed dictionary layer (zh-CN + en), no dependencies.
 *
 * Usage
 *   Components:   const t = useT();            t('nav.gallery')
 *                 t('auth.welcomeBack', { name: user.username })     // `{name}` interpolation
 *                 const { t, rich, fmt, locale, setLocale } = useI18n();
 *                 rich('shell.shortcutHint', { u: <kbd>U</kbd> })   // React nodes in placeholders
 *                 fmt.dateTime(asset.created_at) / fmt.number(n) / fmt.relative(date)
 *   Non-React:    import { t, fmt } from '@/i18n';  // uses the active locale at call time
 *
 * Adding strings
 *   1. Add the key to src/i18n/zh-CN.ts (source of truth) under the right
 *      namespace — or a new namespace object for a new feature, e.g.
 *      `emailVerify: { title: '验证邮箱', sent: '验证邮件已发送至 {email}' }`.
 *      Namespaces roughly follow pages/components (admin, gallery, lightbox…);
 *      shared words live in `common`, navigation labels in `nav`.
 *   2. Add the same key to src/i18n/en.ts. A missing or misspelled key is a
 *      TypeScript error, and t() only accepts keys that exist.
 *   3. Plurals: use `{ one: '{count} image', other: '{count} images' }` and pass
 *      `{ count }`; zh-CN usually needs only `{ other: '{count} 张图片' }`.
 *   Keep brand/protocol names (Lumina, WebDAV, ShareX, PicGo, API Token…) as-is.
 *   Backend error messages are shown as received and are not translated here.
 */
export { I18nProvider, useI18n, useT, type RichFunction } from './I18nProvider';
export {
  LOCALES,
  DEFAULT_LOCALE,
  t,
  fmt,
  getLocale,
  createFormatters,
  translate,
  type Locale,
  type MessageKey,
  type TFunction,
  type Formatters,
} from './core';
export type { MessageParams, PluralMessage } from './types';
