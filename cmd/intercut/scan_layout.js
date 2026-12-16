if (location.protocol !== "https:") return null;
const target = {
  "live.bilibili.com": ".bili-mini-scan-code img, .bili-mini-scan-code canvas",
  "www.douyin.com": "#douyin_login_comp_scan_code_qrcode img, .douyin_login_comp_scan_code_qrcode img"
}[location.hostname];
if (target) {
  const code = Array.from(document.querySelectorAll(target)).find(el => el.getBoundingClientRect().width >= 120);
  if (!code || (code.tagName === "IMG" && !code.naturalWidth)) return null;
  const r = code.getBoundingClientRect();
  return [r.x,r.y,r.width,r.height];
}
for (const frame of document.querySelectorAll("iframe")) {
  const layout = frame.intercutLayout;
  if (!layout || performance.now() - layout.time > 1200 || !Array.isArray(layout.rect)) continue;
  const r = frame.getBoundingClientRect();
  if (!r.width || !r.height) continue;
  const [x,y,w,h] = layout.rect;
  const sx = r.width / frame.offsetWidth, sy = r.height / frame.offsetHeight;
  return [r.x+(frame.clientLeft+x)*sx,r.y+(frame.clientTop+y)*sy,w*sx,h*sy];
}
return null;
