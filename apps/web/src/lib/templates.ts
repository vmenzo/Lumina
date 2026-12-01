import type { Asset } from '@/types';
import { t } from '@/i18n';

export interface CustomLinkTemplate {
  id: string;
  name: string;
  template: string;
}

const STORAGE_KEY = 'lumina_custom_link_templates';

// Built per call so the default name follows the active locale. Saved lists keep
// whatever name they were stored with.
const defaultTemplates = (): CustomLinkTemplate[] => [
  { id: 'md-webp', name: t('templates.markdownThumb'), template: '![{name}]({thumb})' },
  { id: 'html-fig', name: 'HTML Figure', template: '<figure><img src="{url}" alt="{name}" loading="lazy" /><figcaption>{name}</figcaption></figure>' },
];

export function loadCustomTemplates(): CustomLinkTemplate[] {
  if (typeof window === 'undefined') return defaultTemplates();
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return defaultTemplates();
    const parsed = JSON.parse(raw);
    if (Array.isArray(parsed)) return parsed;
  } catch {}
  return defaultTemplates();
}

export function saveCustomTemplates(list: CustomLinkTemplate[]): void {
  if (typeof window === 'undefined') return;
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(list));
  } catch {}
}

export function renderLinkTemplate(template: string, asset: Asset): string {
  return template
    .split('{url}').join(asset.direct_url || '')
    .split('{name}').join(asset.original_name || '')
    .split('{thumb}').join(asset.thumb_url || asset.direct_url || '')
    .split('{share}').join(asset.share_url || '')
    .split('{code}').join(asset.short_code || '');
}
