'use client';

import React, { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useState } from 'react';
import {
  DEFAULT_LOCALE,
  createFormatters,
  detectLocale,
  saveLocale,
  setCurrentLocale,
  translate,
  type Formatters,
  type Locale,
  type MessageKey,
  type TFunction,
} from './core';
import type { MessageParams } from './types';

export type RichFunction = (
  key: MessageKey,
  nodes: Record<string, React.ReactNode>,
  params?: MessageParams,
) => React.ReactNode;

interface I18nCtx {
  locale: Locale;
  setLocale: (locale: Locale) => void;
  t: TFunction;
  /** Like t(), but `{name}` placeholders found in `nodes` are replaced with React elements. */
  rich: RichFunction;
  fmt: Formatters;
}

function makeRich(t: TFunction): RichFunction {
  return (key, nodes, params) => {
    // Interpolate plain params first, leaving the element placeholders intact.
    const message = t(key, params);
    const parts = message.split(/(\{\w+\})/g);
    return parts.map((part, i) => {
      const name = /^\{(\w+)\}$/.exec(part)?.[1];
      if (name && Object.prototype.hasOwnProperty.call(nodes, name)) {
        return <React.Fragment key={i}>{nodes[name]}</React.Fragment>;
      }
      return part;
    });
  };
}

function makeValue(locale: Locale, setLocale: (l: Locale) => void): I18nCtx {
  const t: TFunction = (key, params) => translate(locale, key, params);
  return { locale, setLocale, t, rich: makeRich(t), fmt: createFormatters(locale) };
}

const I18nContext = createContext<I18nCtx>(makeValue(DEFAULT_LOCALE, () => {}));

// Layout effects run before any child's passive effects, so lib/ code calling t()
// from a child's mount effect already sees the detected locale.
const useIsomorphicLayoutEffect = typeof window !== 'undefined' ? useLayoutEffect : useEffect;

export const I18nProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  // Server and first client render are always zh-CN; the real preference is
  // applied in a layout effect right after hydration, so markup never mismatches.
  const [locale, setLocaleState] = useState<Locale>(DEFAULT_LOCALE);

  useIsomorphicLayoutEffect(() => {
    const detected = detectLocale();
    setCurrentLocale(detected);
    setLocaleState(detected);
  }, []);

  useEffect(() => {
    document.documentElement.lang = locale;
    // Keep the tab title and meta description in sync when the user
    // switches language in-app; the server only knows Accept-Language.
    document.title = translate(locale, 'meta.title');
    const description = document.querySelector('meta[name="description"]');
    if (description) description.setAttribute('content', translate(locale, 'meta.description'));
  }, [locale]);

  const setLocale = useCallback((next: Locale) => {
    setCurrentLocale(next);
    saveLocale(next);
    setLocaleState(next);
  }, []);

  const value = useMemo(() => makeValue(locale, setLocale), [locale, setLocale]);
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
};

export const useI18n = () => useContext(I18nContext);
export const useT = () => useContext(I18nContext).t;
