'use client';

import React, { useEffect, useState } from 'react';
import Link from 'next/link';
import { motion } from 'motion/react';
import { FolderPlus, Trash2, Lock, Globe, EyeOff, ExternalLink, Pencil, Copy, Image as ImageIcon, X } from 'lucide-react';
import { api, copyToClipboard, formatAssetLinksBatch } from '@/lib/api';
import type { Album } from '@/types';
import { Protected } from '@/components/AppShell';
import { useToast } from '@/context/ToastContext';
import { useT } from '@/i18n';

function AlbumsContent() {
  const { toast } = useToast();
  const t = useT();
  const [albums, setAlbums] = useState<Album[]>([]);
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [visibility, setVisibility] = useState('public');
  const [password, setPassword] = useState('');
  const [parentId, setParentId] = useState('');
  const [busy, setBusy] = useState(false);

  // Edit album modal state
  const [editing, setEditing] = useState<Album | null>(null);
  const [editTitle, setEditTitle] = useState('');
  const [editDesc, setEditDesc] = useState('');
  const [editVis, setEditVis] = useState('public');
  const [editPwd, setEditPwd] = useState('');
  const [editCover, setEditCover] = useState('');
  const [editParent, setEditParent] = useState('');

  // An album cannot be moved under itself or any of its descendants.
  const descendantIds = (rootId: number): Set<number> => {
    const out = new Set<number>([rootId]);
    let grew = true;
    while (grew) {
      grew = false;
      for (const a of albums) {
        if (a.parent_id != null && out.has(a.parent_id) && !out.has(a.id)) {
          out.add(a.id);
          grew = true;
        }
      }
    }
    return out;
  };

  const load = () => api.listAlbums().then((r) => setAlbums(r.albums || []));
  useEffect(() => {
    load();
  }, []);

  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim()) return;
    setBusy(true);
    try {
      await api.createAlbum({
        title: title.trim(),
        description,
        visibility,
        password,
        parent_id: parentId ? Number(parentId) : null,
      });
      toast(t('albums.created'));
      setTitle('');
      setDescription('');
      setPassword('');
      load();
    } catch (err: unknown) {
      toast(err instanceof Error ? err.message : t('albums.createFailed'), 'error');
    } finally {
      setBusy(false);
    }
  };

  const openEdit = (al: Album) => {
    setEditing(al);
    setEditTitle(al.title);
    setEditDesc(al.description || '');
    setEditVis(al.visibility);
    setEditPwd('');
    setEditCover(al.cover_short_code || '');
    setEditParent(al.parent_id ? String(al.parent_id) : '');
  };

  const saveEdit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!editing) return;
    try {
      const payload: Record<string, unknown> = {
        title: editTitle.trim(),
        description: editDesc,
        visibility: editVis,
        cover_short_code: editCover.trim(),
      };
      if (editVis === 'password' && editPwd.trim()) {
        payload.password = editPwd.trim();
      }
      const currentParent = editing.parent_id ? String(editing.parent_id) : '';
      if (editParent !== currentParent) {
        if (editParent) payload.parent_id = Number(editParent);
        else payload.clear_parent = true;
      }
      await api.updateAlbum(editing.id, payload);
      toast(t('albums.updated'));
      setEditing(null);
      load();
    } catch (err: unknown) {
      toast(err instanceof Error ? err.message : t('albums.updateFailed'), 'error');
    }
  };

  const copyAlbumMarkdown = async (al: Album) => {
    try {
      const res = await api.listAssets({ album_id: String(al.id), limit: '200' });
      const list = res.assets || [];
      if (list.length === 0) {
        toast(t('albums.emptyAlbum'), 'error');
        return;
      }
      const ok = await copyToClipboard(formatAssetLinksBatch(list, 'markdown'));
      toast(ok ? t('albums.markdownCopied', { count: list.length }) : t('albums.copyFailedManual'), ok ? 'success' : 'error');
    } catch {
      toast(t('albums.exportFailed'), 'error');
    }
  };

  const remove = async (id: number) => {
    if (!window.confirm(t('albums.confirmDelete'))) return;
    try {
      await api.deleteAlbum(id);
      toast(t('albums.deleted'));
      load();
    } catch (err: unknown) {
      toast(err instanceof Error ? err.message : t('albums.deleteFailed'), 'error');
    }
  };

  const visibilityLabel: Record<string, string> = {
    public: t('albums.visibility.public'),
    unlisted: t('albums.visibility.unlisted'),
    private: t('albums.visibility.private'),
    password: t('albums.visibility.password'),
  };

  return (
    <div className="page page-wide max-w-[1440px]">
      <div className="page-header">
        <div>
          <h1 className="page-title">{t('albums.title')}</h1>
          <p className="page-subtitle">{t('albums.subtitle')}</p>
        </div>
        {albums.length > 0 && <span className="badge self-start sm:self-auto tabular-nums">{t('albums.count', { count: albums.length })}</span>}
      </div>

      <form onSubmit={create} className="card card-pad space-y-3">
        <div className="section-header">
          <h2 className="section-title">
            <span className="icon-tile w-7 h-7 rounded-lg"><FolderPlus className="w-3.5 h-3.5" /></span>
            {t('albums.newAlbum')}
          </h2>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-[minmax(0,1.2fr)_minmax(0,1.4fr)_minmax(0,1fr)_minmax(0,1fr)_auto] gap-2.5">
          <input
            required
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder={t('albums.namePlaceholder')}
            aria-label={t('albums.nameAria')}
            className="input"
          />
          <input
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder={t('albums.descPlaceholder')}
            aria-label={t('albums.descAria')}
            className="input"
          />
          <select value={parentId} onChange={(e) => setParentId(e.target.value)} aria-label={t('albums.parentAria')} className="select">
            <option value="">{t('albums.topLevel')}</option>
            {albums.map((a) => (
              <option key={a.id} value={a.id}>{t('albums.parentOption', { title: a.title })}</option>
            ))}
          </select>
          <select value={visibility} onChange={(e) => setVisibility(e.target.value)} aria-label={t('albums.visibilityAria')} className="select">
            <option value="public">{t('albums.visibility.publicAlbum')}</option>
            <option value="unlisted">{t('albums.visibility.unlisted')}</option>
            <option value="private">{t('albums.visibility.private')}</option>
            <option value="password">{t('albums.visibility.password')}</option>
          </select>
          <button disabled={busy} type="submit" className="btn-primary sm:col-span-2 lg:col-span-1">
            <FolderPlus className="w-3.5 h-3.5" /> {t('albums.createButton')}
          </button>
          {visibility === 'password' && (
            <input
              type="password"
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={t('albums.passwordPlaceholder')}
              aria-label={t('albums.passwordAria')}
              className="input sm:col-span-2 lg:col-span-5"
            />
          )}
        </div>
      </form>

        <div className="grid grid-cols-1 min-[480px]:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4 gap-4 sm:gap-5">
          {albums.map((al) => (
            <motion.div
              key={al.id}
              initial={{ opacity: 0, y: 8 }}
              animate={{ opacity: 1, y: 0 }}
              className="card card-hover overflow-hidden flex flex-col"
            >
              <Link href={`/gallery?album_id=${al.id}`} className="block aspect-[16/10] bg-black/[0.03] dark:bg-white/[0.03] overflow-hidden relative group">
                {al.cover_url ? (
                  <img src={al.cover_url} alt={al.title} className="w-full h-full object-cover group-hover:scale-[1.04] transition-transform duration-500 ease-out-soft" />
                ) : (
                  <div className="w-full h-full flex items-center justify-center bg-gradient-to-br from-brand-500/[0.08] via-transparent to-brand-fuchsia/[0.06] text-brand-500/50 dark:text-brand-300/40">
                    <ImageIcon className="w-8 h-8" />
                  </div>
                )}
                <span className="absolute inset-x-0 bottom-0 h-16 bg-gradient-to-t from-black/40 to-transparent pointer-events-none" />
                <span className="absolute top-3 right-3 inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-3xs font-medium bg-black/55 text-white backdrop-blur-md border border-white/10">
                  {al.visibility === 'public' && <Globe className="w-3 h-3" />}
                  {al.visibility === 'password' && <Lock className="w-3 h-3" />}
                  {al.visibility === 'private' && <EyeOff className="w-3 h-3" />}
                  {visibilityLabel[al.visibility] || al.visibility}
                </span>
                <span className="absolute bottom-2.5 left-3 text-2xs font-medium text-white/90 tabular-nums">{t('albums.assetCount', { count: al.asset_count })}</span>
              </Link>

              <div className="p-4 flex-1 flex flex-col gap-3">
                <div className="space-y-1 min-w-0">
                  <Link href={`/gallery?album_id=${al.id}`} className="font-semibold text-sm text-neutral-900 dark:text-white hover:text-brand-600 dark:hover:text-brand-300 transition-colors block truncate">
                    {al.title}
                  </Link>
                  <p className="text-xs text-neutral-500 dark:text-neutral-400 line-clamp-2 min-h-[2rem]">{al.description || t('albums.noDescription')}</p>
                </div>

                <div className="mt-auto flex items-center justify-between gap-2 pt-3 divider">
                  <Link href={`/a/${al.slug}`} className="btn-secondary btn-sm">
                    <ExternalLink className="w-3.5 h-3.5" /> {t('albums.sharePage')}
                  </Link>
                  <div className="flex items-center gap-0.5">
                    <button onClick={() => copyAlbumMarkdown(al)} className="btn-icon" title={t('albums.copyMarkdown')} aria-label={t('albums.copyMarkdown')}>
                      <Copy className="w-4 h-4" />
                    </button>
                    <button onClick={() => openEdit(al)} className="btn-icon" title={t('albums.editTooltip')} aria-label={t('albums.editTooltip')}>
                      <Pencil className="w-4 h-4" />
                    </button>
                    <button
                      onClick={() => remove(al.id)}
                      className="btn-icon hover:!text-rose-500 hover:!bg-rose-500/10"
                      title={t('albums.deleteTooltip')}
                      aria-label={t('albums.deleteTooltip')}
                    >
                      <Trash2 className="w-4 h-4" />
                    </button>
                  </div>
                </div>
              </div>
            </motion.div>
          ))}
        </div>

      {/* Edit Album Modal */}
      {editing && (
        <div className="fixed inset-0 z-50">
          <div className="overlay" onClick={() => setEditing(null)} aria-hidden />
          <div className="dialog-wrap pointer-events-none">
            <form
              onSubmit={saveEdit}
              role="dialog"
              aria-modal="true"
              aria-labelledby="edit-album-title"
              className="dialog pointer-events-auto space-y-5 text-xs"
            >
              <div className="sheet-handle" />
              <div className="flex items-center justify-between gap-3">
                <h2 id="edit-album-title" className="section-title text-base">
                  <span className="icon-tile w-8 h-8 rounded-lg"><Pencil className="w-4 h-4" /></span>
                  {t('albums.editTitle')}
                </h2>
                <button type="button" onClick={() => setEditing(null)} className="btn-icon" aria-label={t('common.close')}>
                  <X className="w-4 h-4" />
                </button>
              </div>
              <div className="space-y-3.5">
                <div>
                  <label className="label">{t('albums.fieldTitle')}</label>
                  <input required value={editTitle} onChange={(e) => setEditTitle(e.target.value)} className="input" />
                </div>
                <div>
                  <label className="label">{t('albums.fieldDescription')}</label>
                  <input value={editDesc} onChange={(e) => setEditDesc(e.target.value)} className="input" />
                </div>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
                  <div>
                    <label className="label">{t('albums.fieldParent')}</label>
                    <select value={editParent} onChange={(e) => setEditParent(e.target.value)} className="select">
                      <option value="">{t('albums.topLevel')}</option>
                      {(() => {
                        const blocked = descendantIds(editing.id);
                        return albums
                          .filter((a) => !blocked.has(a.id))
                          .map((a) => (
                            <option key={a.id} value={String(a.id)}>{a.title}</option>
                          ));
                      })()}
                    </select>
                  </div>
                  <div>
                    <label className="label">{t('albums.fieldVisibility')}</label>
                    <select value={editVis} onChange={(e) => setEditVis(e.target.value)} className="select">
                      <option value="public">{t('albums.visibility.publicAlbum')}</option>
                      <option value="unlisted">{t('albums.visibility.unlisted')}</option>
                      <option value="private">{t('albums.visibility.private')}</option>
                      <option value="password">{t('albums.visibility.password')}</option>
                    </select>
                  </div>
                </div>
                <div>
                  <label className="label">{t('albums.fieldCover')}</label>
                  <input value={editCover} onChange={(e) => setEditCover(e.target.value)} placeholder={t('albums.coverPlaceholder')} className="input font-mono" />
                </div>
                {editVis === 'password' && (
                  <div>
                    <label className="label">{t('albums.fieldPassword')}</label>
                    <input type="password" value={editPwd} onChange={(e) => setEditPwd(e.target.value)} className="input" />
                  </div>
                )}
              </div>
              <div className="flex flex-col-reverse sm:flex-row sm:justify-end gap-2 pt-1">
                <button type="button" onClick={() => setEditing(null)} className="btn-secondary">{t('common.cancel')}</button>
                <button type="submit" className="btn-primary">{t('albums.saveChanges')}</button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}

export default function AlbumsPage() {
  return (
    <Protected>
      <AlbumsContent />
    </Protected>
  );
}
