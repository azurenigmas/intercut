// The official frames render the code themselves. Only layout coordinates
// cross frame boundaries, and only between the expected HTTPS origins.
(() => {
  const frames = {
    "https://aq.huya.com": ["https://www.huya.com", "/p/udb_login_v2.html", ".qr-area img.qr-image"],
    "https://passport.douyu.com": ["https://www.douyu.com", "/index/login", ".js-qrcode-con canvas, .js-qrcode-con img"]
  };
  if (window === top) {
    window.addEventListener("message", e => {
      const site = frames[e.origin];
      if (!site || site[0] !== location.origin || e.data?.type !== "intercut-scan-layout") return;
      const frame = Array.from(document.querySelectorAll("iframe")).find(f => f.contentWindow === e.source);
      if (!frame || !frame.src.startsWith(e.origin + site[1])) return;
      frame.intercutLayout = { rect: e.data.rect, time: performance.now() };
    });
    return;
  }
  const site = frames[location.origin];
  if (!site || location.pathname !== site[1]) return;
  setInterval(() => {
    const code = document.querySelector(site[2]);
    if (!code || (code.tagName === "IMG" && !code.naturalWidth)) return;
    const r = code.getBoundingClientRect();
    if (r.width > 0 && r.height > 0)
      parent.postMessage({type:"intercut-scan-layout", rect:[r.x,r.y,r.width,r.height]}, site[0]);
  }, 400);
})();
