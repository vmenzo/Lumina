'use client';

import React, { useCallback, useEffect, useState } from 'react';
import * as Tabs from '@radix-ui/react-tabs';
import {
  ShieldCheck, Users, Layers, Ticket, Settings, ScrollText,
  Sparkles, Ban, CheckCircle2, Trash2, Save, ShieldAlert, Mail, Activity, Copy, Bot
} from 'lucide-react';
import { api, formatBytes, type AnalyticsTrendPoint, type DuplicatesScanResult, type MetricsSummary } from '@/lib/api';
import type { Asset, AuditLog, InviteCode, RolePolicy, User } from '@/types';
import { Protected } from '@/components/AppShell';
import { useAuth } from '@/context/AuthContext';
import { useToast } from '@/context/ToastContext';
import { AISettings } from '@/components/AISettings';
import { SMTPSettings } from '@/components/SMTPSettings';
import { StorageSettings } from '@/components/StorageSettings';
import { useI18n, useT } from '@/i18n';

function SectionError({ message, onRetry }: { message?: string; onRetry: () => void }) {
  const t = useT();
  if (!message) return null;
  return (
    <div role="alert" className="p-3 pl-4 rounded-card bg-rose-500/10 ring-1 ring-inset ring-rose-500/20 text-xs text-rose-600 dark:text-rose-400 flex items-center justify-between gap-3">
      <span className="min-w-0 break-words">{t('admin.loadFailedWith', { message })}</span>
      <button onClick={onRetry} className="btn-danger-solid btn-sm shrink-0">
        {t('common.retry')}
      </button>
    </div>
  );
}

function AdminContent() {
  const { toast } = useToast();
  const { user: me } = useAuth();
  const { t, fmt } = useI18n();
  const [tab, setTab] = useState('overview');
  const [stats, setStats] = useState<Record<string, number>>({});
  const [queueInfo, setQueueInfo] = useState<Record<string, unknown>>({});
  const [siteTrend, setSiteTrend] = useState<AnalyticsTrendPoint[]>([]);
  const [users, setUsers] = useState<User[]>([]);
  const [metrics, setMetrics] = useState<MetricsSummary | null>(null);
  const [policies, setPolicies] = useState<RolePolicy[]>([]);
  const [modItems, setModItems] = useState<Asset[]>([]);
  const [dupScan, setDupScan] = useState<DuplicatesScanResult | null>(null);
  const [dupScanning, setDupScanning] = useState(false);
  const [dupPreview, setDupPreview] = useState<{ count: number; bytes: number } | null>(null);
  const [cleanupArmed, setCleanupArmed] = useState(false);
  const [invites, setInvites] = useState<InviteCode[]>([]);
  const [logs, setLogs] = useState<AuditLog[]>([]);
  const [general, setGeneral] = useState<Record<string, unknown>>({});
  const [security, setSecurity] = useState<Record<string, unknown>>({ referer_mode: 'off', referer_list: [] });
  const [tgBotCfg, setTgBotCfg] = useState<{ enabled: boolean; bot_token: string; bot_token_set: boolean }>({
    enabled: false,
    bot_token: '',
    bot_token_set: false,
  });
  const [tgBindings, setTgBindings] = useState<Array<{ chat_id: number; user_id: number; username: string; telegram_username: string; created_at: string }>>([]);
  const [refererText, setRefererText] = useState('');
  const [ipBlacklistText, setIpBlacklistText] = useState('');
  // 各分段独立加载：任一接口失败只影响该分段，不拖垮整个管理页。
  // loadErrors 记录各分段的失败信息，分段内单独显示错误与重试。
  type AdminSection = 'dashboard' | 'users' | 'policies' | 'moderation' | 'duplicates' | 'invites' | 'settings' | 'logs';
  const [loadErrors, setLoadErrors] = useState<Partial<Record<AdminSection, string>>>({});
  // 两步确认删除：第一次点击只进入待确认状态（6 秒后自动取消），
  // 第二次点击才真正发出删除请求，避免误删。
  const [deleteArmedId, setDeleteArmedId] = useState<number | null>(null);

  const loadSection = useCallback(async (section: AdminSection) => {
    try {
      switch (section) {
        case 'dashboard': {
          const d = await api.adminDashboard();
          setStats(d.stats || {});
          setQueueInfo(d.queue || {});
          api.adminMetricsSummary().then(setMetrics).catch(() => {});
          break;
        }
        case 'users': {
          const u = await api.adminUsers();
          setUsers(u.users || []);
          break;
        }
        case 'policies': {
          const p = await api.adminPolicies();
          setPolicies(p.policies || []);
          break;
        }
        case 'moderation': {
          const m = await api.adminModeration('pending');
          setModItems(m.items || []);
          break;
        }
        case 'duplicates': {
          setDupScanning(true);
          try {
            const d = await api.adminDuplicates();
            setDupScan(d);
            setDupPreview(null);
          } finally {
            setDupScanning(false);
          }
          break;
        }
        case 'invites': {
          const inv = await api.adminInvites();
          setInvites(inv.invites || []);
          break;
        }
        case 'settings': {
          const s = await api.adminSettings();
          setGeneral(s.general || {});
          const sec = s.security || { referer_mode: 'off', referer_list: [] };
          setSecurity(sec);
          const tb = (s.telegram_bot || {}) as Record<string, unknown>;
          setTgBotCfg({
            enabled: tb.enabled === true,
            bot_token: typeof tb.bot_token === 'string' ? tb.bot_token : '',
            bot_token_set: tb.bot_token_set === true,
          });
          api.adminTelegramBindings().then((r) => setTgBindings(r.bindings || [])).catch(() => {});
          const list = Array.isArray(sec.referer_list) ? (sec.referer_list as string[]) : [];
          setRefererText(list.join('\n'));
          const ips = Array.isArray(sec.ip_blacklist) ? (sec.ip_blacklist as string[]) : [];
          setIpBlacklistText(ips.join('\n'));
          break;
        }
        case 'logs': {
          const l = await api.adminLogs();
          setLogs(l.logs || []);
          break;
        }
      }
      setLoadErrors((prev) => {
        if (!prev[section]) return prev;
        const next = { ...prev };
        delete next[section];
        return next;
      });
    } catch (e: unknown) {
      setLoadErrors((prev) => ({ ...prev, [section]: e instanceof Error ? e.message : t('common.loadFailed') }));
    }
  }, []);

  const loadAll = useCallback(async () => {
    const sections: AdminSection[] = ['dashboard', 'users', 'policies', 'moderation', 'duplicates', 'invites', 'settings', 'logs'];
    await Promise.allSettled(sections.map((s) => loadSection(s)));
    api.adminAnalytics().then((r) => setSiteTrend(r.trend || [])).catch(() => {});
  }, [loadSection]);

  useEffect(() => {
    loadAll();
  }, [loadAll]);

  const updatePolicyField = (role: string, patch: Partial<RolePolicy>) => {
    setPolicies((prev) => prev.map((p) => (p.role === role ? { ...p, ...patch } : p)));
  };

  return (
    <div className="page max-w-7xl">
      <div className="page-header">
        <div className="flex items-start gap-3 min-w-0">
          <span className="icon-tile w-10 h-10 hidden sm:inline-flex"><ShieldCheck className="w-5 h-5" /></span>
          <div className="min-w-0">
            <h1 className="page-title">{t('admin.title')}</h1>
            <p className="page-subtitle">{t('admin.subtitle')}</p>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <button
            onClick={async () => {
              try {
                const r = await api.adminTestStorage();
                toast(t('admin.storageTestDone', { ms: r.elapsed_ms }));
                loadAll();
              } catch (e: unknown) {
                toast(e instanceof Error ? e.message : t('admin.storageTestFailed'), 'error');
              }
            }}
            className="btn-secondary flex-1 sm:flex-none"
          >
            <Layers className="w-3.5 h-3.5" /> {t('admin.testStorage')}
          </button>
        <button
          onClick={async () => {
            try {
              const r = await api.adminRunGC();
              toast(t('admin.gcDone', { expired: r.gc_result.expired_assets || 0, objects: r.gc_result.gc_objects || 0 }));
              loadAll();
            } catch (e: unknown) {
              toast(e instanceof Error ? e.message : t('admin.gcFailed'), 'error');
            }
          }}
          className="btn-primary flex-1 sm:flex-none"
        >
          <Sparkles className="w-3.5 h-3.5" /> {t('admin.runGc')}
        </button>
        </div>
      </div>

      <Tabs.Root value={tab} onValueChange={setTab} className="space-y-6">
        <div className="-mx-4 px-4 sm:mx-0 sm:px-0 overflow-x-auto no-scrollbar">
        <Tabs.List aria-label={t('admin.tabsAria')} className="seg flex w-max sm:w-auto sm:flex-wrap">
          {[
            { id: 'overview', label: t('admin.tabs.overview'), icon: ShieldCheck },
            { id: 'users', label: t('admin.tabs.users'), icon: Users },
            { id: 'policies', label: t('admin.tabs.policies'), icon: Layers },
            { id: 'moderation', label: t('admin.tabs.moderation', { count: modItems.length }), icon: Ban },
            { id: 'duplicates', label: t('admin.tabs.duplicates'), icon: Copy },
            { id: 'invites', label: t('admin.tabs.invites'), icon: Ticket },
            { id: 'settings', label: t('admin.tabs.settings'), icon: Settings },
            { id: 'ai', label: t('admin.tabs.ai'), icon: Sparkles },
            { id: 'smtp', label: t('admin.tabs.smtp'), icon: Mail },
            { id: 'storage', label: t('admin.tabs.storage'), icon: Layers },
            { id: 'logs', label: t('admin.tabs.logs'), icon: ScrollText },
          ].map((item) => (
            <Tabs.Trigger
              key={item.id}
              value={item.id}
              className="group seg-item min-h-[2.25rem] shrink-0 data-[state=active]:bg-white dark:data-[state=active]:bg-white/[0.1] data-[state=active]:text-neutral-900 dark:data-[state=active]:text-white data-[state=active]:shadow-[0_1px_3px_rgba(0,0,0,0.08)]"
            >
              <item.icon className="w-3.5 h-3.5 group-data-[state=active]:text-brand-600 dark:group-data-[state=active]:text-brand-300" /> {item.label}
            </Tabs.Trigger>
          ))}
        </Tabs.List>
        </div>

        <Tabs.Content value="overview" className="space-y-4">
          <SectionError message={loadErrors.dashboard} onRetry={() => loadSection('dashboard')} />
          <div className="grid grid-cols-2 lg:grid-cols-4 gap-3 sm:gap-4">
            {[
              { label: t('admin.stats.users'), val: stats.total_users ?? 0 },
              { label: t('admin.stats.assets'), val: stats.total_assets ?? 0 },
              { label: t('admin.stats.objects'), val: stats.total_objects ?? 0 },
              { label: t('admin.stats.saved'), val: formatBytes(stats.saved_bytes ?? 0) },
              { label: t('admin.stats.local'), val: formatBytes(stats.local_bytes ?? 0) },
              { label: t('admin.stats.r2'), val: formatBytes(stats.r2_bytes ?? 0) },
              { label: t('admin.stats.views'), val: stats.total_views ?? 0 },
              { label: t('admin.stats.pending'), val: stats.pending_mod ?? 0 },
            ].map((c) => (
              <div key={c.label} className="card p-4 min-w-0">
                <div className="text-2xs text-neutral-500 dark:text-neutral-400 truncate">{c.label}</div>
                <div className="text-lg sm:text-xl font-semibold font-mono mt-1.5 tabular-nums truncate text-neutral-900 dark:text-white">{c.val}</div>
              </div>
            ))}
          </div>
          {metrics && (
            <div className="card card-pad space-y-3 text-xs">
              <div className="section-title"><Activity className="w-4 h-4 text-brand-500" /> {t('admin.metricsTitle')}</div>
              <div className="grid grid-cols-2 lg:grid-cols-4 gap-2">
                <div className="well px-3 py-2">{t('admin.metricsGoroutines')}<strong className="block mt-0.5 font-mono text-xs text-neutral-800 dark:text-neutral-200">{fmt.number(metrics.runtime.goroutines)}</strong></div>
                <div className="well px-3 py-2">{t('admin.metricsHeap')}<strong className="block mt-0.5 font-mono text-xs text-neutral-800 dark:text-neutral-200">{formatBytes(metrics.runtime.heap_alloc_bytes)}</strong></div>
                <div className="well px-3 py-2">{t('admin.metricsGc')}<strong className="block mt-0.5 font-mono text-xs text-neutral-800 dark:text-neutral-200">{fmt.number(metrics.runtime.gc_cycles)}</strong></div>
                <div className="well px-3 py-2">{t('admin.metricsDbPool')}<strong className="block mt-0.5 font-mono text-xs text-neutral-800 dark:text-neutral-200">{t('admin.metricsPoolLine', { acquired: metrics.db_pool.acquired, total: metrics.db_pool.total, idle: metrics.db_pool.idle, max: metrics.db_pool.max })}</strong></div>
              </div>
              <p className="text-2xs text-neutral-400 font-mono break-all">{t('admin.metricsScrapeHint')}</p>
            </div>
          )}
          {siteTrend.length > 0 && (
            <div className="card card-pad space-y-3 text-xs">
              <div className="section-header flex-wrap">
                <span className="section-title">{t('admin.trendTitle')}</span>
                <div className="flex items-center gap-3 text-2xs text-neutral-400">
                  <span className="flex items-center gap-1"><span className="w-2.5 h-2.5 rounded-sm bg-brand-500 inline-block" /> {t('admin.views')}</span>
                  <span className="flex items-center gap-1"><span className="w-2.5 h-2.5 rounded-sm bg-emerald-500 inline-block" /> {t('admin.uploads')}</span>
                </div>
              </div>
              <div className="flex items-end justify-between gap-1 sm:gap-2 h-36 pt-2 overflow-x-auto no-scrollbar">
                {siteTrend.map((pt) => {
                  const maxV = Math.max(1, ...siteTrend.map((x) => x.views));
                  const maxU = Math.max(1, ...siteTrend.map((x) => x.uploads));
                  return (
                    <div key={pt.date} className="flex-1 min-w-[18px] flex flex-col items-center gap-1 h-full justify-end">
                      <div className="w-full flex items-end justify-center gap-0.5 flex-1">
                        <div title={t('admin.viewsTitle', { date: pt.date, count: pt.views })} style={{ height: `${Math.max(4, Math.round((pt.views / maxV) * 100))}%` }} className="w-2 rounded-t bg-brand-500/85 dark:bg-brand-400/85" />
                        <div title={t('admin.uploadsTitle', { date: pt.date, count: pt.uploads })} style={{ height: `${Math.max(4, Math.round((pt.uploads / maxU) * 100))}%` }} className="w-2 rounded-t bg-emerald-500/85" />
                      </div>
                      <span className="text-[9px] font-mono text-neutral-400">{pt.date.slice(3)}</span>
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          <div className="card card-pad text-xs space-y-3">
            <div className="section-title">{t('admin.queueTitle')}</div>
            <pre className="well p-3 font-mono text-2xs overflow-x-auto text-neutral-600 dark:text-neutral-300">
              {JSON.stringify(queueInfo, null, 2)}
            </pre>
          </div>
        </Tabs.Content>

        <Tabs.Content value="users" className="space-y-4">
          <SectionError message={loadErrors.users} onRetry={() => loadSection('users')} />
          <div className="card overflow-hidden">
            <div className="table-wrap">
            <table className="table min-w-[560px]">
              <thead>
                <tr>
                  <th className="pl-4 sm:pl-5">{t('admin.usersTable.user')}</th>
                  <th>{t('admin.usersTable.role')}</th>
                  <th>{t('admin.usersTable.usage')}</th>
                  <th>{t('admin.usersTable.status')}</th>
                  <th className="pr-4 sm:pr-5 text-right">{t('common.actions')}</th>
                </tr>
              </thead>
              <tbody>
                {users.map((u) => (
                  <tr key={u.id}>
                    <td className="pl-4 sm:pl-5">
                      <div className="flex items-center gap-2.5 min-w-0">
                        <span className="w-8 h-8 rounded-full bg-brand-500/10 text-brand-700 dark:text-brand-200 flex items-center justify-center font-semibold uppercase shrink-0">{u.username[0]}</span>
                        <div className="min-w-0">
                          <div className="font-medium truncate">{u.username}</div>
                          <div className="text-2xs text-neutral-400 truncate">{u.email}</div>
                        </div>
                      </div>
                    </td>
                    <td>
                      <select
                        value={u.role}
                        onChange={async (e) => {
                          try {
                            await api.adminUpdateUser(u.id, { role: e.target.value, status: u.status });
                            toast(t('admin.roleUpdated'));
                            loadAll();
                          } catch (err: unknown) {
                            toast(err instanceof Error ? err.message : t('admin.roleUpdateFailed'), 'error');
                          }
                        }}
                        className="select select-sm w-auto min-w-[6.5rem]"
                      >
                        <option value="user">user</option>
                        <option value="pro">pro</option>
                        <option value="admin">admin</option>
                      </select>
                    </td>
                    <td className="font-mono tabular-nums whitespace-nowrap text-neutral-600 dark:text-neutral-300">
                      {formatBytes(u.storage_used_bytes)} / {formatBytes(u.storage_quota_bytes)}
                    </td>
                    <td><span className={`badge ${u.status === 'active' ? 'badge-success' : 'badge-danger'}`}>{u.status}</span></td>
                    <td className="pr-4 sm:pr-5 text-right">
                      <div className="inline-flex items-center gap-2">
                        <button
                          onClick={async () => {
                            try {
                              await api.adminUpdateUser(u.id, { role: u.role, status: u.status === 'active' ? 'banned' : 'active' });
                              toast(t('admin.statusUpdated'));
                              loadAll();
                            } catch (err: unknown) {
                              toast(err instanceof Error ? err.message : t('admin.statusUpdateFailed'), 'error');
                            }
                          }}
                          className={`btn-sm ${u.status === 'active' ? 'btn-danger' : 'btn-secondary'}`}
                        >
                          {u.status === 'active' ? t('admin.ban') : t('admin.unban')}
                        </button>
                        {me?.id !== u.id && (
                          <button
                            title={t('admin.deleteUserHint')}
                            onClick={async () => {
                              if (deleteArmedId !== u.id) {
                                setDeleteArmedId(u.id);
                                setTimeout(() => setDeleteArmedId((cur) => (cur === u.id ? null : cur)), 6000);
                                return;
                              }
                              setDeleteArmedId(null);
                              try {
                                const res = await api.adminDeleteUser(u.id);
                                toast(t('admin.userDeleted', { name: u.username, count: res.deleted_assets }));
                                loadSection('users');
                              } catch (err: unknown) {
                                toast(err instanceof Error ? err.message : t('admin.userDeleteFailed'), 'error');
                              }
                            }}
                            className={`btn-sm ${deleteArmedId === u.id ? 'btn-danger-solid' : 'btn-danger'}`}
                          >
                            {deleteArmedId === u.id ? t('admin.confirmDeleteUser') : t('admin.deleteUser')}
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            </div>
          </div>
        </Tabs.Content>

        {/* Editable Role Policy Matrix */}
        <Tabs.Content value="policies" className="grid grid-cols-1 md:grid-cols-2 gap-4">
          <div className="col-span-full"><SectionError message={loadErrors.policies} onRetry={() => loadSection('policies')} /></div>
          {policies.map((p) => (
            <div key={p.role} className="card card-pad space-y-4 text-xs">
              <div className="section-header">
                <span className="section-title min-w-0"><span className="truncate">{p.display_name}</span> <span className="badge badge-brand font-mono">{p.role}</span></span>
                <button
                  onClick={async () => {
                    try {
                      await api.adminUpdatePolicy(p.role, p);
                      toast(t('admin.policySaved', { name: p.display_name }));
                      loadAll();
                    } catch (e: unknown) {
                      toast(e instanceof Error ? e.message : t('admin.policySaveFailed'), 'error');
                    }
                  }}
                  className="btn-primary btn-sm shrink-0"
                >
                  <Save className="w-3.5 h-3.5" /> {t('common.save')}
                </button>
              </div>

              <div className="grid grid-cols-1 min-[420px]:grid-cols-2 gap-3">
                <div>
                  <label className="label">{t('admin.policy.quotaGb')}</label>
                  <input
                    type="number"
                    min={0.1}
                    step={0.5}
                    value={Number((p.storage_quota_bytes / 1024 / 1024 / 1024).toFixed(2))}
                    onChange={(e) => updatePolicyField(p.role, { storage_quota_bytes: Math.round(Number(e.target.value) * 1024 * 1024 * 1024) })}
                    className="input font-mono"
                  />
                </div>
                <div>
                  <label className="label">{t('admin.policy.maxFileMb')}</label>
                  <input
                    type="number"
                    min={1}
                    value={Math.round(p.max_file_size_bytes / 1024 / 1024)}
                    onChange={(e) => updatePolicyField(p.role, { max_file_size_bytes: Math.round(Number(e.target.value) * 1024 * 1024) })}
                    className="input font-mono"
                  />
                </div>
                <div>
                  <label className="label">{t('admin.policy.ratePerMin')}</label>
                  <input
                    type="number"
                    min={1}
                    max={100000}
                    value={p.rate_limit_per_min}
                    onChange={(e) => updatePolicyField(p.role, { rate_limit_per_min: Number(e.target.value) })}
                    className="input font-mono"
                  />
                </div>
                <div>
                  <label className="label">{t('admin.policy.monthlyLimit')}</label>
                  <input
                    type="number"
                    min={0}
                    value={p.monthly_upload_limit ?? 0}
                    onChange={(e) => updatePolicyField(p.role, { monthly_upload_limit: Number(e.target.value) })}
                    className="input font-mono"
                  />
                </div>
                <div>
                  <label className="label">{t('admin.policy.defaultEngine')}</label>
                  <select
                    value={p.default_engine}
                    onChange={(e) => updatePolicyField(p.role, { default_engine: e.target.value })}
                    className="select"
                  >
                    <option value="smart">smart</option>
                    <option value="local">local</option>
                    <option value="r2">r2</option>
                  </select>
                </div>
                <div className="flex items-end">
                  <label className="w-full flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well cursor-pointer">
                    <input
                      type="checkbox"
                      checked={p.require_moderation}
                      onChange={(e) => updatePolicyField(p.role, { require_moderation: e.target.checked })}
                    />
                    <span>{t('admin.policy.requireModeration')}</span>
                  </label>
                </div>
              </div>
            </div>
          ))}
        </Tabs.Content>

        <Tabs.Content value="moderation" className="grid grid-cols-1 min-[480px]:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 gap-4">
          <div className="col-span-full"><SectionError message={loadErrors.moderation} onRetry={() => loadSection('moderation')} /></div>
          {modItems.length === 0 ? (
            <div className="col-span-full empty-state text-xs"><CheckCircle2 className="w-7 h-7 text-emerald-500/70" />{t('admin.noPending')}</div>
          ) : (
            modItems.map((m) => (
              <div key={m.id} className="card overflow-hidden">
                <img src={m.thumb_url || m.direct_url} alt={m.original_name} className="w-full aspect-[4/3] object-cover bg-black/[0.04] dark:bg-white/[0.04]" />
                <div className="p-3.5 space-y-3 text-xs">
                  <div className="font-medium truncate">{m.original_name}</div>
                  <div className="flex gap-2">
                    <button
                      onClick={async () => {
                        try {
                          await api.adminModerateAction(m.object_id, 'pass');
                          toast(t('admin.approved'));
                          loadAll();
                        } catch (e: unknown) {
                          toast(e instanceof Error ? e.message : t('admin.approveFailed'), 'error');
                        }
                      }}
                      className="btn btn-sm flex-1 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 hover:bg-emerald-500/[0.16]"
                    >
                      <CheckCircle2 className="w-3.5 h-3.5" /> {t('admin.approve')}
                    </button>
                    <button
                      onClick={async () => {
                        try {
                          await api.adminModerateAction(m.object_id, 'block', '违规内容');
                          toast(t('admin.blocked'));
                          loadAll();
                        } catch (e: unknown) {
                          toast(e instanceof Error ? e.message : t('admin.blockFailed'), 'error');
                        }
                      }}
                      className="btn-danger btn-sm flex-1"
                    >
                      <Trash2 className="w-3.5 h-3.5" /> {t('admin.block')}
                    </button>
                  </div>
                </div>
              </div>
            ))
          )}
        </Tabs.Content>

        <Tabs.Content value="duplicates" className="space-y-4 text-xs">
          <SectionError message={loadErrors.duplicates} onRetry={() => loadSection('duplicates')} />
          <div className="card card-pad space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <button
                onClick={() => loadSection('duplicates')}
                disabled={dupScanning}
                className="btn-primary"
              >
                <Copy className="w-3.5 h-3.5" /> {dupScanning ? t('admin.dup.scanning') : t('admin.dup.scan')}
              </button>
              {dupScan && dupScan.total_groups > 0 && (
                <>
                  <button
                    onClick={async () => {
                      try {
                        const r = await api.adminCleanupDuplicates(true);
                        setDupPreview({ count: r.total_extra_assets, bytes: r.total_reclaimable_bytes });
                        setDupScan(r);
                        toast(t('admin.dup.previewDone', { count: r.total_extra_assets, bytes: formatBytes(r.total_reclaimable_bytes) }));
                      } catch (e: unknown) {
                        toast(e instanceof Error ? e.message : t('admin.dup.previewFailed'), 'error');
                      }
                    }}
                    className="btn-secondary"
                  >
                    {t('admin.dup.preview')}
                  </button>
                  <button
                    onClick={async () => {
                      if (!cleanupArmed) {
                        setCleanupArmed(true);
                        setTimeout(() => setCleanupArmed(false), 6000);
                        return;
                      }
                      setCleanupArmed(false);
                      try {
                        const r = await api.adminCleanupDuplicates(false);
                        toast(t('admin.dup.cleanupDone', { count: r.deleted_assets, bytes: formatBytes(r.freed_bytes) }));
                        setDupPreview(null);
                        loadSection('duplicates');
                      } catch (e: unknown) {
                        toast(e instanceof Error ? e.message : t('admin.dup.cleanupFailed'), 'error');
                      }
                    }}
                    className={`btn-sm ${cleanupArmed ? 'btn-danger-solid' : 'btn-danger'}`}
                  >
                    {cleanupArmed ? t('admin.dup.confirmCleanup') : t('admin.dup.cleanup')}
                  </button>
                </>
              )}
            </div>
            {dupScan && (
              <p className="text-neutral-500 dark:text-neutral-400">
                {dupScan.total_groups === 0
                  ? t('admin.dup.noGroups')
                  : t('admin.dup.summary', { groups: dupScan.total_groups, count: dupScan.total_extra_assets, bytes: formatBytes(dupScan.total_reclaimable_bytes) })}
              </p>
            )}
            {dupPreview && (
              <p className="text-brand-600 dark:text-brand-300">
                {t('admin.dup.previewDone', { count: dupPreview.count, bytes: formatBytes(dupPreview.bytes) })}
              </p>
            )}
          </div>
          {(dupScan?.groups || []).map((g) => (
            <div key={g.object_id} className="card overflow-hidden">
              <div className="p-4 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0">
                    <div className="font-mono text-2xs text-neutral-500 dark:text-neutral-400 truncate">{t('admin.dup.sha')}: {g.sha256}</div>
                    <div className="text-neutral-500 dark:text-neutral-400 mt-0.5">{t('admin.dup.copies', { count: g.assets.length })} · {t('admin.dup.size')}: {formatBytes(g.size_bytes)}</div>
                  </div>
                  {g.moderation_status === 'blocked' && <span className="badge badge-danger shrink-0">{t('admin.dup.blocked')}</span>}
                </div>
                {g.moderation_status === 'blocked' && (
                  <p className="text-2xs text-rose-500 dark:text-rose-400">{t('admin.dup.blockedHint')}</p>
                )}
                <div className="space-y-2">
                  {g.assets.map((a) => (
                    <div key={a.asset_id} className="flex items-center gap-3 well px-3 py-2">
                      {a.thumb_url ? (
                        <img src={a.thumb_url} alt={a.original_name} className="w-12 h-12 rounded object-cover bg-black/[0.04] dark:bg-white/[0.04] shrink-0" />
                      ) : (
                        <span className="w-12 h-12 rounded bg-black/[0.04] dark:bg-white/[0.04] shrink-0" />
                      )}
                      <div className="min-w-0 flex-1">
                        <div className="font-medium truncate">{a.original_name}</div>
                        <div className="text-2xs text-neutral-400 truncate">{t('admin.dup.owner')}: {a.username} · {t('admin.dup.created')}: {fmt.dateTime(a.created_at)}</div>
                      </div>
                      {a.in_trash && <span className="badge shrink-0">{t('admin.dup.inTrash')}</span>}
                      <span className={`badge shrink-0 ${a.keep ? 'badge-success' : ''}`}>{a.keep ? t('admin.dup.keep') : t('admin.dup.toDelete')}</span>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          ))}
        </Tabs.Content>

        <Tabs.Content value="invites" className="space-y-4 text-xs">
          <SectionError message={loadErrors.invites} onRetry={() => loadSection('invites')} />
          <button
            onClick={async () => {
              try {
                await api.adminCreateInvites(5, 'user', 1, 30);
                toast(t('admin.invitesCreated'));
                loadAll();
              } catch (e: unknown) {
                toast(e instanceof Error ? e.message : t('admin.invitesCreateFailed'), 'error');
              }
            }}
            className="btn-primary"
          >
            <Ticket className="w-3.5 h-3.5" /> {t('admin.createInvites')}
          </button>
          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
            {invites.map((c) => (
              <div key={c.id} className="card p-4 flex items-center justify-between gap-3">
                <span className="font-mono font-medium text-sm truncate select-all">{c.code}</span>
                <span className="badge font-mono shrink-0">{c.used_count}/{c.max_uses} · {c.role}</span>
              </div>
            ))}
          </div>
        </Tabs.Content>

        <Tabs.Content value="ai"><AISettings /></Tabs.Content>
        <Tabs.Content value="smtp"><SMTPSettings /></Tabs.Content>
        <Tabs.Content value="storage"><StorageSettings /></Tabs.Content>

        {/* General + Referer Security Settings */}
        <Tabs.Content value="settings" className="grid grid-cols-1 lg:grid-cols-2 gap-6 text-xs">
          <div className="col-span-full"><SectionError message={loadErrors.settings} onRetry={() => loadSection('settings')} /></div>
          <div className="card card-pad space-y-4">
            <div className="section-title"><Settings className="w-4 h-4 text-brand-500" /> {t('admin.site.title')}</div>
            <div className="space-y-3">
              <input
                value={String(general.site_name || '')}
                onChange={(e) => setGeneral({ ...general, site_name: e.target.value })}
                placeholder={t('admin.site.name')}
                className="input"
              />
              <input
                value={String(general.site_subtitle || '')}
                onChange={(e) => setGeneral({ ...general, site_subtitle: e.target.value })}
                placeholder={t('admin.site.subtitle')}
                className="input"
              />
              <input
                value={String(general.site_announcement || '')}
                onChange={(e) => setGeneral({ ...general, site_announcement: e.target.value })}
                placeholder={t('admin.site.announcement')}
                className="input"
              />
              <input
                value={String(general.site_icp || '')}
                onChange={(e) => setGeneral({ ...general, site_icp: e.target.value })}
                placeholder={t('admin.site.icp')}
                className="input"
              />
            </div>
            <div className="grid grid-cols-1 min-[420px]:grid-cols-3 gap-2">
              <label className="flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well cursor-pointer">
                <input
                  type="checkbox"
                  checked={Boolean(general.allow_registration)}
                  onChange={(e) => setGeneral({ ...general, allow_registration: e.target.checked })}
                />
                {t('admin.site.allowRegistration')}
              </label>
              <label className="flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well cursor-pointer">
                <input
                  type="checkbox"
                  checked={Boolean(general.require_invite_code)}
                  onChange={(e) => setGeneral({ ...general, require_invite_code: e.target.checked })}
                />
                {t('admin.site.requireInvite')}
              </label>
              <label className="flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well cursor-pointer">
                <input
                  type="checkbox"
                  checked={Boolean(general.allow_guest_upload)}
                  onChange={(e) => setGeneral({ ...general, allow_guest_upload: e.target.checked })}
                />
                {t('admin.site.allowGuestUpload')}
              </label>
            </div>
            <div>
              <label htmlFor="guest-expire-hours" className="label">{t('admin.site.guestExpire')}</label>
              <input
                id="guest-expire-hours" type="number" min={1} max={8760} step={1}
                value={Number(general.guest_expire_hours ?? 24)}
                onChange={(e) => setGeneral({ ...general, guest_expire_hours: Number(e.target.value) })}
                className="input"
              />
              <p className="hint">{t('admin.site.guestExpireHint')}</p>
            </div>
            <button
              onClick={async () => {
                try {
                  await api.adminSaveSetting('general', general);
                  toast(t('admin.site.saved'));
                } catch (e) { toast(e instanceof Error ? e.message : t('common.saveFailed'), 'error'); }
              }}
              className="btn-primary"
            >
              {t('admin.site.save')}
            </button>
          </div>

          <div className="card card-pad space-y-4">
            <div className="section-title">
              <ShieldAlert className="w-4 h-4 text-brand-500" /> {t('admin.security.title')}
            </div>
            <div>
              <label className="label">{t('admin.security.mode')}</label>
              <select
                value={String(security.referer_mode || 'off')}
                onChange={(e) => setSecurity({ ...security, referer_mode: e.target.value })}
                className="select"
              >
                <option value="off">{t('admin.security.off')}</option>
                <option value="whitelist">{t('admin.security.whitelist')}</option>
                <option value="blacklist">{t('admin.security.blacklist')}</option>
              </select>
            </div>
            <div>
              <label className="label">{t('admin.security.domains')}</label>
              <textarea
                rows={4}
                value={refererText}
                onChange={(e) => setRefererText(e.target.value)}
                placeholder={'yourdomain.com\nblog.yourdomain.com'}
                className="input font-mono"
              />
            </div>
            <label className="flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well cursor-pointer text-xs">
              <input
                type="checkbox"
                checked={Boolean(security.block_empty_referer)}
                onChange={(e) => setSecurity({ ...security, block_empty_referer: e.target.checked })}
              />
              {t('admin.security.blockEmpty')}
            </label>
            <div>
              <label className="label">{t('admin.security.ipBlacklist')}</label>
              <textarea
                rows={3}
                value={ipBlacklistText}
                onChange={(e) => setIpBlacklistText(e.target.value)}
                placeholder={'1.2.3.4\n5.6.7.8'}
                className="input font-mono"
              />
            </div>
            <button
              onClick={async () => {
                const domains = refererText
                  .split(/[\n,]/)
                  .map((s) => s.trim())
                  .filter(Boolean);
                const ipList = ipBlacklistText
                  .split(/[\n,]/)
                  .map((s) => s.trim())
                  .filter(Boolean);
                await api.adminSaveSetting('security', { ...security, referer_list: domains, ip_blacklist: ipList });
                toast(t('admin.security.saved'));
              }}
              className="btn-primary"
            >
              {t('admin.security.save')}
            </button>
          </div>

          <div className="card card-pad space-y-4 lg:col-span-2">
            <div className="section-title"><Bot className="w-4 h-4 text-brand-500 shrink-0" /> {t('admin.tgbot.title')}</div>
            <p className="text-xs text-neutral-500 dark:text-neutral-400">{t('admin.tgbot.desc')}</p>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <label className="flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well cursor-pointer">
                <input
                  type="checkbox"
                  checked={tgBotCfg.enabled}
                  onChange={(e) => setTgBotCfg({ ...tgBotCfg, enabled: e.target.checked })}
                />
                {t('admin.tgbot.enabled')}
              </label>
              <div>
                <label className="label">{t('admin.tgbot.token')}</label>
                <input
                  type="password"
                  value={tgBotCfg.bot_token}
                  onChange={(e) => setTgBotCfg({ ...tgBotCfg, bot_token: e.target.value })}
                  placeholder={t('admin.tgbot.tokenPlaceholder')}
                  className="input font-mono"
                />
              </div>
            </div>
            <div className="flex flex-wrap gap-2">
              <button
                onClick={async () => {
                  try {
                    await api.adminSaveSetting('telegram_bot', tgBotCfg);
                    toast(t('admin.tgbot.saved'));
                  } catch (e: unknown) {
                    toast(e instanceof Error ? e.message : t('common.saveFailed'), 'error');
                  }
                }}
                className="btn-primary"
              >
                {t('admin.tgbot.save')}
              </button>
              <button
                onClick={async () => {
                  try {
                    const res = await api.adminTestTelegramBot({ bot_token: tgBotCfg.bot_token });
                    toast(res.username ? `${t('admin.tgbot.testSent')} @${res.username}` : t('admin.tgbot.testSent'));
                  } catch (e: unknown) {
                    toast(e instanceof Error ? e.message : t('admin.tgbot.testFailed'), 'error');
                  }
                }}
                className="btn-secondary"
              >
                {t('admin.tgbot.test')}
              </button>
            </div>
            <div className="space-y-2">
              <div className="font-medium text-sm">{t('admin.tgbot.bindingsTitle')}</div>
              {tgBindings.length === 0 && <p className="text-xs text-neutral-500 dark:text-neutral-400">{t('admin.tgbot.bindingsEmpty')}</p>}
              {tgBindings.map((b) => (
                <div key={b.chat_id} className="flex items-center justify-between gap-2 py-2 pl-3.5 pr-1.5 well text-xs">
                  <div className="min-w-0">
                    <div className="font-medium truncate">@{b.telegram_username || b.chat_id} · {b.username}</div>
                    <div className="text-2xs text-neutral-400 font-mono">Chat ID {b.chat_id} · {new Date(b.created_at).toLocaleString()}</div>
                  </div>
                  <button
                    type="button"
                    className="btn-icon hover:text-rose-500 hover:bg-rose-500/10 dark:hover:text-rose-400 dark:hover:bg-rose-500/10"
                    aria-label={t('admin.tgbot.bindingsUnbind')}
                    onClick={async () => {
                      try {
                        await api.adminUnbindTelegram(b.chat_id);
                        setTgBindings((prev) => prev.filter((x) => x.chat_id !== b.chat_id));
                        toast(t('admin.tgbot.bindingsUnbound'));
                      } catch (e: unknown) {
                        toast(e instanceof Error ? e.message : t('common.saveFailed'), 'error');
                      }
                    }}
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              ))}
            </div>
          </div>


        </Tabs.Content>

        <Tabs.Content value="logs" className="card divide-y divide-black/[0.05] dark:divide-white/[0.06] overflow-hidden text-xs">
          {loadErrors.logs && <div className="p-3"><SectionError message={loadErrors.logs} onRetry={() => loadSection('logs')} /></div>}
          {logs.length === 0 && !loadErrors.logs && <div className="py-12 text-center text-neutral-400">{t('admin.noLogs')}</div>}
          {logs.map((l) => (
            <div key={l.id} className="px-4 sm:px-5 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-1 sm:gap-3 hover:bg-black/[0.015] dark:hover:bg-white/[0.02] transition-colors">
              <div className="min-w-0 break-words">
                <span className="font-medium">{l.username}</span> · <span className="font-mono text-brand-600 dark:text-brand-300">{l.action}</span>
                <span className="text-neutral-400 ml-2">({l.target_type}:{l.target_id})</span>
              </div>
              <span className="text-2xs font-mono text-neutral-400 tabular-nums shrink-0">{fmt.dateTime(l.created_at)}</span>
            </div>
          ))}
        </Tabs.Content>
      </Tabs.Root>
    </div>
  );
}

export default function AdminPage() {
  return (
    <Protected adminOnly>
      <AdminContent />
    </Protected>
  );
}
