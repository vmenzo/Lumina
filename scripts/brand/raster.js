// usage: node raster.js <svgdir> <webPublic> <extDir>   (run with NODE_PATH pointing at apps/web/node_modules)
const sharp = require('sharp');
const fs = require('fs');
const [svgDir, pub, ext] = process.argv.slice(2);
const svg = (n) => fs.readFileSync(`${svgDir}/${n}.svg`);
const png = (n, size, file, opaque) => {
  let p = sharp(svg(n), { density: 72 * Math.ceil(size / 512) * 4 }).resize(size, size);
  if (opaque) p = p.flatten({ background: '#6366F1' });
  return p.png({ compressionLevel: 9 }).toFile(file);
};
function ico(pngs) {
  const header = Buffer.alloc(6); header.writeUInt16LE(0, 0); header.writeUInt16LE(1, 2); header.writeUInt16LE(pngs.length, 4);
  const dir = Buffer.alloc(16 * pngs.length); let offset = 6 + dir.length;
  pngs.forEach(({ size, buf }, i) => {
    const o = i * 16; dir[o] = size >= 256 ? 0 : size; dir[o + 1] = size >= 256 ? 0 : size;
    dir.writeUInt16LE(1, o + 4); dir.writeUInt16LE(32, o + 6); dir.writeUInt32LE(buf.length, o + 8); dir.writeUInt32LE(offset, o + 12);
    offset += buf.length;
  });
  return Buffer.concat([header, dir, ...pngs.map((p) => p.buf)]);
}
(async () => {
  fs.copyFileSync(`${svgDir}/icon.svg`, `${pub}/icon.svg`);
  await png('icon', 192, `${pub}/icon-192.png`);
  await png('icon', 512, `${pub}/icon-512.png`);
  await png('icon', 512, `${pub}/logo.png`);
  await png('maskable', 192, `${pub}/icon-maskable-192.png`, true);
  await png('maskable', 512, `${pub}/icon-maskable-512.png`, true);
  await png('apple', 180, `${pub}/apple-touch-icon.png`, true);
  const icoPngs = [];
  for (const size of [16, 32, 48]) icoPngs.push({ size, buf: await sharp(svg('icon')).resize(size, size).png().toBuffer() });
  fs.writeFileSync(`${pub}/favicon.ico`, ico(icoPngs));
  for (const size of [16, 32, 48, 128]) await png('icon', size, `${ext}/icon-${size}.png`);
  console.log('ok');
})();
