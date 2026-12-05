/* 嵌入模式判定放在外部文件里，避免内联脚本被 mplay 的 CSP 拦截。 */
(function () {
  var q = new URLSearchParams(location.search);
  if (q.get('embed') === '1') document.documentElement.classList.add('embed');
})();
