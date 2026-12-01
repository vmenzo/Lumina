'use client';

import React, { useEffect, useRef, useState } from 'react';
import * as Switch from '@radix-ui/react-switch';
import * as Tabs from '@radix-ui/react-tabs';
import { Stamp, Trash2, Save, Type, Image as ImageIcon, CheckCircle2, Plus, ExternalLink, Upload, Images } from 'lucide-react';
import { api, directUploadFile } from '@/lib/api';
import type { Asset, WatermarkPreset } from '@/types';
import { Protected } from '@/components/AppShell';
import { useToast } from '@/context/ToastContext';
import { translate, useI18n, LOCALES, type MessageKey } from '@/i18n';

function WatermarkContent() {
  const { toast } = useToast();
  const { t, locale } = useI18n();
  const logoInputRef = useRef<HTMLInputElement | null>(null);

  const [presets, setPresets] = useState<WatermarkPreset[]>([]);
  const [recentAssets, setRecentAssets] = useState<Asset[]>([]);
  const [sampleIdx, setSampleIdx] = useState(0);
  const [showLogoPicker, setShowLogoPicker] = useState(false);
  const [uploadingLogo, setUploadingLogo] = useState(false);

  const [editingId, setEditingId] = useState<number | null>(null);
  const [mode, setMode] = useState<'text' | 'image'>('text');
  const [name, setName] = useState(() => t('watermarks.defaultPresetName'));
  const [textContent, setTextContent] = useState('© Lumina');
  const [imageUrl, setImageUrl] = useState('');
  const [fontSize, setFontSize] = useState(24);
  const [scale, setScale] = useState(0.25);
  const [textColor, setTextColor] = useState('#FFFFFF');
  const [opacity, setOpacity] = useState(0.55);
  const [position, setPosition] = useState('soea');
  const [offsetX, setOffsetX] = useState(0);
  const [offsetY, setOffsetY] = useState(0);
  const [angle, setAngle] = useState(-25);
  const [tiled, setTiled] = useState(false);

  const load = () => api.listWatermarks().then((r) => setPresets(r.presets || []));
  useEffect(() => {
    load();
    api.listAssets({ limit: '12' }).then((r) => setRecentAssets(r.assets || [])).catch(() => {});
  }, []);

  // The default preset names are prefilled form values; follow a locale switch
  // while creating a new preset and the user hasn't typed their own name.
  useEffect(() => {
    if (editingId !== null) return;
    const defaults: MessageKey[] = ['watermarks.defaultPresetName', 'watermarks.newPresetName'];
    setName((current) => {
      const key = defaults.find((k) => LOCALES.some((l) => translate(l, k) === current));
      return key ? translate(locale, key) : current;
    });
  }, [locale]);

  const sampleAsset = recentAssets[sampleIdx] || null;

  const resetForm = () => {
    setEditingId(null);
    setName(t('watermarks.newPresetName'));
    setMode('text');
    setTextContent('© Lumina');
    setImageUrl('');
    setFontSize(24);
    setScale(0.25);
    setTextColor('#FFFFFF');
    setOpacity(0.55);
    setPosition('soea');
    setOffsetX(0);
    setOffsetY(0);
    setAngle(-25);
    setTiled(false);
  };

  const loadPresetIntoEditor = (p: WatermarkPreset) => {
    setEditingId(p.id);
    setName(p.name);
    setMode(p.mode || 'text');
    setTextContent(p.text_content || '');
    setImageUrl(p.image_url || '');
    setFontSize(p.font_size || 24);
    setScale(p.scale || 0.25);
    setTextColor(p.text_color || '#FFFFFF');
    setOpacity(p.opacity || 0.55);
    setPosition(p.position || 'soea');
    setOffsetX(p.offset_x || 0);
    setOffsetY(p.offset_y || 0);
    setAngle(p.angle || 0);
    setTiled(Boolean(p.tiled));
  };

  const handleUploadLogo = async (file: File) => {
    setUploadingLogo(true);
    try {
      const res = await directUploadFile(file, {
        engine: 'smart',
        visibility: 'unlisted',
        strip_gps: true,
      });
      setImageUrl(res.asset.direct_url);
      setMode('image');
      toast(t('watermarks.logoUploaded'));
    } catch (err: unknown) {
      toast(err instanceof Error ? err.message : t('watermarks.logoUploadFailed'), 'error');
    } finally {
      setUploadingLogo(false);
    }
  };

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    if (mode === 'image' && !imageUrl.trim()) {
      toast(t('watermarks.logoRequired'), 'error');
      return;
    }
    try {
      await api.saveWatermark({
        ...(editingId ? { id: editingId } : {}),
        name,
        mode,
        text_content: textContent,
        image_url: imageUrl,
        font_size: fontSize,
        scale,
        text_color: textColor,
        opacity,
        position,
        offset_x: offsetX,
        offset_y: offsetY,
        angle,
        tiled,
        is_default: true,
      });
      toast(editingId ? t('watermarks.presetUpdated') : t('watermarks.presetSaved'));
      setEditingId(null);
      load();
    } catch (err: unknown) {
      toast(err instanceof Error ? err.message : t('common.saveFailed'), 'error');
    }
  };

  const posMap: Record<string, string> = {
    nowe: 'items-start justify-start',
    no: 'items-start justify-center',
    noea: 'items-start justify-end',
    we: 'items-center justify-start',
    ce: 'items-center justify-center',
    ea: 'items-center justify-end',
    sowe: 'items-end justify-start',
    so: 'items-end justify-center',
    soea: 'items-end justify-end',
  };

  return (
    <div className="page max-w-7xl">
      <div className="page-header">
        <div>
          <h1 className="page-title">{t('watermarks.title')}</h1>
        </div>
        {editingId && (
          <button onClick={resetForm} className="btn-secondary self-start sm:self-auto">
            <Plus className="w-3.5 h-3.5" /> {t('watermarks.newPreset')}
          </button>
        )}
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)] gap-4 sm:gap-6 items-start">
        {/* Live Preview Canvas */}
        <div className="relative aspect-[4/3] sm:aspect-[16/10] lg:aspect-auto lg:h-[26rem] xl:h-[30rem] lg:sticky lg:top-[calc(var(--topbar-h)+env(safe-area-inset-top)+1rem)] rounded-card overflow-hidden bg-gradient-to-br from-neutral-800 via-neutral-700 to-neutral-900 border border-black/[0.08] dark:border-white/[0.08] shadow-card dark:shadow-card-dark p-4 sm:p-6 flex">
          {sampleAsset && (
            <img
              src={sampleAsset.thumb_url || sampleAsset.direct_url}
              alt="sample"
              className="absolute inset-0 w-full h-full object-cover opacity-60 pointer-events-none"
            />
          )}
          <div className={`w-full h-full flex ${posMap[position] || 'items-end justify-end'} relative overflow-hidden`}>
            {mode === 'image' ? (
              imageUrl ? (
                <img
                  src={imageUrl}
                  alt="Watermark Logo"
                  style={{ opacity, width: `${Math.round(scale * 100)}%`, transform: `translate(${offsetX}px, ${offsetY}px) rotate(${angle}deg)` }}
                  className="max-h-36 object-contain select-none pointer-events-none"
                />
              ) : (
                <span className="text-xs text-white/70">{t('watermarks.pickLogoHint')}</span>
              )
            ) : tiled ? (
              <div className="absolute inset-0 grid grid-cols-3 gap-6 place-items-center pointer-events-none">
                {Array.from({ length: 9 }).map((_, i) => (
                  <span
                    key={i}
                    style={{ color: textColor, opacity, fontSize: `${Math.max(12, fontSize * 0.7)}px`, transform: `rotate(${angle}deg)` }}
                    className="font-semibold select-none whitespace-nowrap drop-shadow"
                  >
                    {textContent}
                  </span>
                ))}
              </div>
            ) : (
              <span
                style={{ color: textColor, opacity, fontSize: `${fontSize}px`, transform: `translate(${offsetX}px, ${offsetY}px) rotate(${angle}deg)` }}
                className="font-semibold select-none drop-shadow"
              >
                {textContent}
              </span>
            )}
          </div>
          <div className="absolute top-3 left-3 right-3 sm:top-3.5 sm:left-4 sm:right-4 flex items-center justify-between gap-2">
            <span className="px-2 py-0.5 rounded-full bg-black/50 backdrop-blur-md ring-1 ring-white/10 text-3xs uppercase tracking-widest text-white/80">
              Preview
            </span>
            {recentAssets.length > 1 && (
              <button
                type="button"
                onClick={() => setSampleIdx((i) => (i + 1) % recentAssets.length)}
                className="min-h-[2rem] px-3 rounded-full bg-black/55 hover:bg-black/75 backdrop-blur-md ring-1 ring-white/10 text-2xs font-medium text-white/90 transition-colors"
              >
                {t('watermarks.switchSample')}
              </button>
            )}
          </div>
        </div>

        {/* Controls */}
        <form onSubmit={save} className="card card-pad sm:p-6 space-y-5 text-xs">
          <Tabs.Root value={mode} onValueChange={(v) => setMode(v as 'text' | 'image')}>
            <Tabs.List className="seg grid grid-cols-2 w-full sm:inline-flex sm:w-auto">
              <Tabs.Trigger value="text" className="seg-item data-[state=active]:bg-white dark:data-[state=active]:bg-white/[0.1] data-[state=active]:text-neutral-900 dark:data-[state=active]:text-white data-[state=active]:shadow-[0_1px_3px_rgba(0,0,0,0.08)]">
                <Type className="w-3.5 h-3.5" /> {t('watermarks.textMode')}
              </Tabs.Trigger>
              <Tabs.Trigger value="image" className="seg-item data-[state=active]:bg-white dark:data-[state=active]:bg-white/[0.1] data-[state=active]:text-neutral-900 dark:data-[state=active]:text-white data-[state=active]:shadow-[0_1px_3px_rgba(0,0,0,0.08)]">
                <ImageIcon className="w-3.5 h-3.5" /> {t('watermarks.imageMode')}
              </Tabs.Trigger>
            </Tabs.List>
          </Tabs.Root>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-x-4 gap-y-4">
            <div>
              <label className="label">{t('watermarks.presetName')}</label>
              <input required value={name} onChange={(e) => setName(e.target.value)} className="input" />
            </div>

            {mode === 'text' ? (
              <div>
                <label className="label">{t('watermarks.watermarkText')}</label>
                <input value={textContent} onChange={(e) => setTextContent(e.target.value)} className="input" />
              </div>
            ) : (
              <div className="sm:col-span-2 space-y-2">
                <label className="label mb-0">{t('watermarks.logoImage')}</label>
                <div className="flex flex-wrap gap-2">
                  <input
                    value={imageUrl}
                    onChange={(e) => setImageUrl(e.target.value)}
                    placeholder={t('watermarks.logoUrlPlaceholder')}
                    className="input flex-1 min-w-0 basis-full sm:basis-[180px] font-mono"
                  />
                  <button
                    type="button"
                    disabled={uploadingLogo}
                    onClick={() => logoInputRef.current?.click()}
                    className="btn-secondary flex-1 sm:flex-none"
                  >
                    <Upload className="w-3.5 h-3.5" /> {uploadingLogo ? t('watermarks.uploading') : t('watermarks.uploadImage')}
                  </button>
                  {recentAssets.length > 0 && (
                    <button
                      type="button"
                      onClick={() => setShowLogoPicker((v) => !v)}
                      className={`btn-secondary flex-1 sm:flex-none ${showLogoPicker ? 'chip-active' : ''}`}
                    >
                      <Images className="w-3.5 h-3.5" /> {t('watermarks.pickFromGallery')}
                    </button>
                  )}
                  <input
                    ref={logoInputRef}
                    type="file"
                    accept="image/png,image/jpeg,image/webp"
                    className="hidden"
                    onChange={(e) => {
                      const f = e.target.files?.[0];
                      if (f) handleUploadLogo(f);
                      e.target.value = '';
                    }}
                  />
                </div>
                {showLogoPicker && recentAssets.length > 0 && (
                  <div className="well p-2.5 grid grid-cols-4 min-[420px]:grid-cols-6 gap-2">
                    {recentAssets.map((a) => (
                      <button
                        key={a.id}
                        type="button"
                        onClick={() => {
                          setImageUrl(a.direct_url);
                          setShowLogoPicker(false);
                        }}
                        className={`aspect-square rounded-lg overflow-hidden border-2 transition-colors ${
                          imageUrl === a.direct_url ? 'border-brand-500 ring-2 ring-brand-500/25' : 'border-transparent hover:border-neutral-400'
                        }`}
                        title={a.original_name}
                      >
                        <img src={a.thumb_url || a.direct_url} alt={a.original_name} className="w-full h-full object-cover" />
                      </button>
                    ))}
                  </div>
                )}
              </div>
            )}

            {mode === 'text' ? (
              <div>
                <label className="label">{t('watermarks.fontSize', { size: fontSize })}</label>
                <input type="range" min={12} max={64} value={fontSize} onChange={(e) => setFontSize(Number(e.target.value))} className="w-full h-5 cursor-pointer" />
              </div>
            ) : (
              <div>
                <label className="label">{t('watermarks.scale', { pct: Math.round(scale * 100) })}</label>
                <input type="range" min={0.1} max={0.6} step={0.05} value={scale} onChange={(e) => setScale(Number(e.target.value))} className="w-full h-5 cursor-pointer" />
              </div>
            )}

            <div>
              <label className="label">{t('watermarks.opacity', { pct: Math.round(opacity * 100) })}</label>
              <input type="range" min={0.1} max={1} step={0.05} value={opacity} onChange={(e) => setOpacity(Number(e.target.value))} className="w-full h-5 cursor-pointer" />
            </div>
            <div>
              <label className="label">{t('watermarks.position')}</label>
              <select value={position} onChange={(e) => setPosition(e.target.value)} className="select">
                <option value="nowe">{t('watermarks.positions.nowe')}</option>
                <option value="no">{t('watermarks.positions.no')}</option>
                <option value="noea">{t('watermarks.positions.noea')}</option>
                <option value="we">{t('watermarks.positions.we')}</option>
                <option value="ce">{t('watermarks.positions.ce')}</option>
                <option value="ea">{t('watermarks.positions.ea')}</option>
                <option value="sowe">{t('watermarks.positions.sowe')}</option>
                <option value="so">{t('watermarks.positions.so')}</option>
                <option value="soea">{t('watermarks.positions.soea')}</option>
              </select>
            </div>
            <div>
              <label className="label">{t('watermarks.angle', { deg: angle })}</label>
              <input type="range" min={-45} max={45} value={angle} onChange={(e) => setAngle(Number(e.target.value))} className="w-full h-5 cursor-pointer" />
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3 pt-4 divider">
            <div className="flex items-center gap-5">
              {mode === 'text' && (
                <label className="flex items-center gap-2">
                  <span className="text-neutral-500 dark:text-neutral-400">{t('watermarks.color')}</span>
                  <input type="color" value={textColor} onChange={(e) => setTextColor(e.target.value)} className="w-9 h-9 p-0.5 rounded-lg border border-black/[0.08] dark:border-white/[0.1] bg-transparent cursor-pointer" />
                </label>
              )}
              <label className="flex items-center gap-2 min-h-[2.5rem] cursor-pointer text-neutral-700 dark:text-neutral-200">
                <Switch.Root
                  checked={tiled}
                  onCheckedChange={setTiled}
                  className="w-9 h-5 shrink-0 rounded-full bg-neutral-200 dark:bg-white/15 data-[state=checked]:bg-brand-500 relative transition-colors"
                >
                  <Switch.Thumb className="block w-4 h-4 rounded-full bg-white shadow-sm translate-x-0.5 data-[state=checked]:translate-x-[18px] transition-transform" />
                </Switch.Root>
                <span>{t('watermarks.tiled')}</span>
              </label>
            </div>

            <button type="submit" className="btn-primary w-full sm:w-auto">
              <Save className="w-3.5 h-3.5" /> {editingId ? t('watermarks.updatePreset') : t('watermarks.savePreset')}
            </button>
          </div>
        </form>
      </div>

      {/* Saved Presets */}
      <section className="space-y-3">
        <div className="section-header">
          <h2 className="section-title">{t('watermarks.presets')}</h2>
          <span className="badge tabular-nums">{presets.length}</span>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4 gap-3 sm:gap-4">
          {presets.map((p) => (
            <div
              key={p.id}
              onClick={() => loadPresetIntoEditor(p)}
              className={`card card-hover p-4 cursor-pointer flex flex-col gap-3 text-xs ${
                editingId === p.id ? '!border-brand-500/60 ring-2 ring-brand-500/20' : ''
              }`}
            >
              <div className="flex items-start justify-between gap-2">
                <div className="flex items-center gap-2.5 min-w-0">
                  <span className="icon-tile w-8 h-8 rounded-lg"><Stamp className="w-4 h-4" /></span>
                  <div className="min-w-0">
                    <div className="font-medium flex items-center gap-1.5 text-neutral-900 dark:text-neutral-100">
                      <span className="truncate">{p.name}</span>
                      {p.is_default && (
                        <span className="badge-success badge">{t('watermarks.defaultBadge')}</span>
                      )}
                    </div>
                    <div className="text-2xs text-neutral-400 truncate mt-0.5">
                      {p.mode === 'image' ? t('watermarks.imageMode') : p.text_content} · {p.tiled ? t('watermarks.tiledSummary') : p.position} · {Math.round(p.opacity * 100)}%
                    </div>
                  </div>
                </div>
                <button
                  onClick={async (e) => {
                    e.stopPropagation();
                    try {
                      await api.deleteWatermark(p.id);
                      if (editingId === p.id) resetForm();
                      toast(t('watermarks.deleted'));
                      load();
                    } catch (err: unknown) {
                      toast(err instanceof Error ? err.message : t('common.deleteFailed'), 'error');
                    }
                  }}
                  aria-label={t('watermarks.deletePreset')}
                  className="btn-icon -mr-1.5 -mt-1.5 hover:!text-rose-500 hover:!bg-rose-500/10"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>

              <div className="flex items-center justify-between gap-2 pt-2.5 divider">
                {!p.is_default ? (
                  <button
                    onClick={async (e) => {
                      e.stopPropagation();
                      try {
                        await api.setDefaultWatermark(p.id);
                        toast(t('watermarks.defaultSet'));
                        load();
                      } catch (err: unknown) {
                        toast(err instanceof Error ? err.message : t('watermarks.setDefaultFailed'), 'error');
                      }
                    }}
                    className="min-h-[2rem] text-2xs font-medium text-neutral-500 hover:text-brand-600 dark:hover:text-brand-300 flex items-center gap-1 transition-colors"
                  >
                    <CheckCircle2 className="w-3.5 h-3.5" /> {t('watermarks.setDefault')}
                  </button>
                ) : (
                  <span className="min-h-[2rem] text-2xs font-medium text-emerald-600 dark:text-emerald-400 flex items-center gap-1">
                    <CheckCircle2 className="w-3.5 h-3.5" /> {t('watermarks.currentDefault')}
                  </span>
                )}
                {sampleAsset && (
                  <a
                    href={sampleAsset.watermark_url ? (sampleAsset.watermark_url.includes("preset_id=") ? sampleAsset.watermark_url.replace(/preset_id=\d+/, `preset_id=${p.id}`) : `${sampleAsset.watermark_url}${sampleAsset.watermark_url.includes("?") ? "&" : "?"}preset_id=${p.id}`) : `/raw/${sampleAsset.short_code}/watermark?preset_id=${p.id}`}
                    target="_blank"
                    rel="noreferrer"
                    onClick={(e) => e.stopPropagation()}
                    className="min-h-[2rem] text-2xs text-neutral-400 hover:text-brand-600 dark:hover:text-brand-300 flex items-center gap-1 transition-colors"
                  >
                    {t('watermarks.previewResult')} <ExternalLink className="w-3 h-3" />
                  </a>
                )}
              </div>
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}

export default function WatermarkPage() {
  return (
    <Protected>
      <WatermarkContent />
    </Protected>
  );
}
