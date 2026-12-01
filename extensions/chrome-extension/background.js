chrome.runtime.onInstalled.addListener(() => {
  chrome.contextMenus.create({
    id: 'lumina-save-image',
    title: '一键转存到 Lumina 图床',
    contexts: ['image'],
  });
});

async function uploadViaRemote(base, token, srcUrl) {
  const res = await fetch(`${base}/api/v1/upload/remote`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-API-Token': token,
    },
    body: JSON.stringify({
      url: srcUrl,
      engine: 'smart',
      visibility: 'public',
    }),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok || !data.asset) {
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return { asset: data.asset, instant: Boolean(data.instant) };
}

async function uploadViaBrowserFallback(base, token, srcUrl) {
  const imgRes = await fetch(srcUrl);
  if (!imgRes.ok) throw new Error(`浏览器拉取原图失败 (${imgRes.status})`);
  const blob = await imgRes.blob();
  const ext = (blob.type.split('/')[1] || 'jpg').replace('jpeg', 'jpg').replace('+xml', '');
  const filename = `ext_${Date.now()}.${ext}`;
  const fd = new FormData();
  fd.append('file', blob, filename);
  fd.append('engine', 'smart');

  const res = await fetch(`${base}/api/v1/upload`, {
    method: 'POST',
    headers: { 'X-API-Token': token },
    body: fd,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok || !data.data?.asset) {
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return { asset: data.data.asset, instant: Boolean(data.instant) };
}

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  if (info.menuItemId !== 'lumina-save-image' || !info.srcUrl) return;

  const cfg = await chrome.storage.sync.get({
    serverUrl: '',
    apiToken: '',
    copyFormat: 'markdown',
  });

  const base = (cfg.serverUrl || '').replace(/\/+$/, '');
  if (!base || !cfg.apiToken) {
    chrome.notifications.create({
      type: 'basic',
      iconUrl: 'icon-128.png',
      title: 'Lumina 光匣未配置',
      message: '请先点击浏览器右上角 Lumina 图标填写图床地址与 API Token。',
    });
    return;
  }

  try {
    let result;
    if (info.srcUrl.startsWith('data:') || info.srcUrl.startsWith('blob:')) {
      result = await uploadViaBrowserFallback(base, cfg.apiToken, info.srcUrl);
    } else {
      try {
        result = await uploadViaRemote(base, cfg.apiToken, info.srcUrl);
      } catch {
        // Fallback for Referer-protected or login-gated images
        result = await uploadViaBrowserFallback(base, cfg.apiToken, info.srcUrl);
      }
    }

    const asset = result.asset;
    const textToCopy =
      cfg.copyFormat === 'direct'
        ? asset.direct_url
        : cfg.copyFormat === 'html'
        ? `<img src="${asset.direct_url}" alt="${asset.original_name}" />`
        : `![${asset.original_name}](${asset.direct_url})`;

    let copied = false;
    if (tab && tab.id && tab.url && /^https?:\/\//.test(tab.url)) {
      try {
        const resArr = await chrome.scripting.executeScript({
          target: { tabId: tab.id },
          func: async (txt) => {
            try {
              await navigator.clipboard.writeText(txt);
              return true;
            } catch {
              return false;
            }
          },
          args: [textToCopy],
        });
        copied = Boolean(resArr?.[0]?.result);
      } catch {
        copied = false;
      }
    }

    chrome.notifications.create({
      type: 'basic',
      iconUrl: 'icon-128.png',
      title: result.instant
        ? (copied ? '⚡ 秒传成功 · 已复制外链' : '⚡ 秒传成功（请从画廊复制链接）')
        : (copied ? '转存成功 · 已复制外链' : '转存成功（当前页面限制自动复制）'),
      message: asset.direct_url,
    });
  } catch (err) {
    chrome.notifications.create({
      type: 'basic',
      iconUrl: 'icon-128.png',
      title: 'Lumina 转存失败',
      message: err.message || '请检查图床地址与 Token 配置',
    });
  }
});
