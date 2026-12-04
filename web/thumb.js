// 全站统一的「歌曲图标」：有封面用封面，没有就用歌名首字/首字母。
// 曲库、搜索结果、收藏、播放列表都用它，保证四处长得一样。
// 首字图标永远垫在封面图下面——图还在加载、取不到、或对端离线时，看到的都是首字，不会空格也不会破图。
(function () {
  function hue(str) {
    let h = 0;
    for (let i = 0; i < String(str).length; i++) h = (h * 31 + String(str).charCodeAt(i)) % 360;
    return h;
  }

  function placeholder(title, seed) {
    const raw = String(title || '').trim();
    const ph = document.createElement('div');
    ph.className = 'ph';
    ph.style.setProperty('--hue', String(hue(raw || seed || '?')));
    ph.textContent = Array.from(raw)[0] ? Array.from(raw)[0].toUpperCase() : '♪';
    return ph;
  }

  // opt: { title, cover, seed }
  // cover 为空 = 确定没有封面，只出首字；有值就盖上 img，加载失败自动撤掉。
  function make(opt) {
    opt = opt || {};
    const thumb = document.createElement('div');
    thumb.className = 'thumb';
    thumb.appendChild(placeholder(opt.title, opt.seed));
    if (opt.cover) {
      const img = document.createElement('img');
      img.loading = 'lazy';
      img.alt = '';
      img.src = opt.cover;
      img.addEventListener('error', function () { img.remove(); }, { once: true });
      thumb.appendChild(img);
    }
    return thumb;
  }

  window.MPThumb = { make: make, placeholder: placeholder, hue: hue };
})();
