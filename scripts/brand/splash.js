// usage: NODE_PATH=... node splash.js <iconSvg> <outDir>  -> prints JSON list of {file, media}
const sharp = require('sharp');
const fs = require('fs');
const [iconSvg, outDir] = process.argv.slice(2);
const devices = [
  [440, 956, 3], [402, 874, 3], [430, 932, 3], [393, 852, 3], [428, 926, 3], [390, 844, 3],
  [414, 896, 3], [414, 896, 2], [375, 812, 3], [414, 736, 3], [375, 667, 2], [320, 568, 2],
  [1032, 1376, 2], [1024, 1366, 2], [834, 1210, 2], [834, 1194, 2], [820, 1180, 2], [834, 1112, 2],
  [810, 1080, 2], [768, 1024, 2], [744, 1133, 2],
];
(async () => {
  fs.mkdirSync(outDir, { recursive: true });
  const list = [];
  for (const [w, h, dpr] of devices) {
    const W = w * dpr, H = h * dpr;
    const iconSize = Math.round(Math.min(W, H) * 0.24);
    const icon = await sharp(fs.readFileSync(iconSvg), { density: 300 }).resize(iconSize, iconSize).png().toBuffer();
    const textSvg = Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${Math.round(iconSize * 0.5)}"><text x="50%" y="62%" text-anchor="middle" font-family="Inter, -apple-system, Helvetica, Arial, sans-serif" font-weight="600" font-size="${Math.round(iconSize * 0.2)}" fill="#F4F4F5" letter-spacing="-0.5">Lumina</text></svg>`);
    const file = `splash-${W}x${H}.png`;
    const top = Math.round(H / 2 - iconSize * 0.62);
    await sharp({ create: { width: W, height: H, channels: 3, background: '#0A0A0C' } })
      .composite([
        { input: icon, left: Math.round((W - iconSize) / 2), top },
        { input: textSvg, left: 0, top: top + iconSize + Math.round(iconSize * 0.08) },
      ])
      .png({ compressionLevel: 9, palette: true })
      .toFile(`${outDir}/${file}`);
    list.push({ url: `/splash/${file}`, media: `(device-width: ${w}px) and (device-height: ${h}px) and (-webkit-device-pixel-ratio: ${dpr}) and (orientation: portrait)` });
  }
  // Paste this list into apps/web/src/app/apple-splash.ts if devices change.
  console.log(JSON.stringify(list, null, 2));

})();
