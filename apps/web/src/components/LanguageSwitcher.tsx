'use client';

import React from 'react';
import * as DropdownMenu from '@radix-ui/react-dropdown-menu';
import { Check, Languages } from 'lucide-react';
import { LOCALES, useI18n, type Locale } from '@/i18n';

/** Radio items to drop into an existing Radix DropdownMenu.Content (account menu). */
export const LanguageMenuItems: React.FC = () => {
  const { t, locale, setLocale } = useI18n();
  return (
    <>
      <DropdownMenu.Label className="px-2.5 pt-1.5 pb-1 eyebrow flex items-center gap-1.5">
        <Languages className="w-3 h-3" />
        {t('language.label')}
      </DropdownMenu.Label>
      <DropdownMenu.RadioGroup value={locale} onValueChange={(v) => setLocale(v as Locale)}>
        {LOCALES.map((l) => (
          <DropdownMenu.RadioItem key={l} value={l} lang={l} className="menu-item">
            <span className="w-4 h-4 flex items-center justify-center">
              <DropdownMenu.ItemIndicator>
                <Check className="w-3.5 h-3.5 text-brand-500 dark:text-brand-300" />
              </DropdownMenu.ItemIndicator>
            </span>
            <span>{t(`language.${l}`)}</span>
          </DropdownMenu.RadioItem>
        ))}
      </DropdownMenu.RadioGroup>
    </>
  );
};

/** Compact icon button with a language menu (top bars: login page, guest navbar). */
export const LanguageMenuButton: React.FC = () => {
  const { t, locale, setLocale } = useI18n();
  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger asChild>
        <button type="button" className="btn-icon" title={t('language.switchTo')} aria-label={t('language.switchTo')}>
          <Languages className="w-4 h-4" />
        </button>
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content sideOffset={8} align="end" collisionPadding={12} className="menu min-w-[10rem]">
          <DropdownMenu.RadioGroup value={locale} onValueChange={(v) => setLocale(v as Locale)}>
            {LOCALES.map((l) => (
              <DropdownMenu.RadioItem key={l} value={l} lang={l} className="menu-item">
                <span className="w-4 h-4 flex items-center justify-center">
                  <DropdownMenu.ItemIndicator>
                    <Check className="w-3.5 h-3.5 text-brand-500 dark:text-brand-300" />
                  </DropdownMenu.ItemIndicator>
                </span>
                <span>{t(`language.${l}`)}</span>
              </DropdownMenu.RadioItem>
            ))}
          </DropdownMenu.RadioGroup>
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
};

/** Segmented control (profile page preferences). */
export const LanguageSegmented: React.FC<{ className?: string }> = ({ className = '' }) => {
  const { t, locale, setLocale } = useI18n();
  return (
    <div role="radiogroup" aria-label={t('language.label')} className={`seg ${className}`}>
      {LOCALES.map((l) => (
        <button
          key={l}
          type="button"
          role="radio"
          lang={l}
          aria-checked={locale === l}
          onClick={() => setLocale(l)}
          className={`seg-item ${locale === l ? 'seg-item-active' : ''}`}
        >
          {t(`language.${l}`)}
        </button>
      ))}
    </div>
  );
};
