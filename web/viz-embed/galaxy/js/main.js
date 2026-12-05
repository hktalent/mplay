/* ═══════════════════════════════════════════════════════════════
   MAIN INITIALIZATION AND STARTUP
   ═══════════════════════════════════════════════════════════════ */

// Main initialization function
function initializeApp() {
  Logger.info('CosmosVault Pro v2.0 - Initializing...');

  try {
    // Initialize Three.js scene
    initScene();

    // Setup event listeners
    setupEventListeners();

    // Initialize scenes
    initializeScenes();

    // Hide loading screen
    hideLoadingScreen();

    // Initialize API connections
    initializeAPIs();

    Logger.info('CosmosVault Pro v2.0 initialized successfully');
  } catch (err) {
    Logger.error(`Initialization failed: ${err.message}`);
    alert('Error loading CosmosVault:\n' + err.message);
  }
}

// Setup all event listeners
function setupEventListeners() {
  // Window events
  window.addEventListener('resize', onResize);
  window.addEventListener('keydown', onKeydown);

  // Mouse events
  window.addEventListener('mousemove', onMouseMove);
  window.addEventListener('click', onMouseClick);
  window.addEventListener('wheel', onWheel, { passive: false });

  // Canvas drag events
  const canvas = document.getElementById(CONFIG.CANVAS_ID);
  canvas.addEventListener('mousedown', onDragStart);
  window.addEventListener('mousemove', onDragMove);
  window.addEventListener('mouseup', onDragEnd);
  if (window.ResizeObserver) new ResizeObserver(onResize).observe(canvas);

  // Touch events
  canvas.addEventListener('touchstart', onTouchStart, { passive: false });
  canvas.addEventListener('touchmove', onTouchMove, { passive: false });
  canvas.addEventListener('touchend', onTouchEnd);

  Logger.info('Event listeners configured');
}

// Start the application when DOM is ready
document.addEventListener('DOMContentLoaded', initializeApp);

// Handle any uncaught errors gracefully
window.addEventListener('error', (event) => {
  Logger.error(`Uncaught error: ${event.message}`);
});


// mplay 内嵌：锁定太阳系、速度全开、保留鼠标拖拽。
(function () {
  const embed = new URLSearchParams(location.search).get('embed') === '1';
  if (!embed) return;
  let fullSpeed = 5;
  function apply() {
    try {
      setView('solar');
      state.autoRotate = false;
      setSpeed(fullSpeed);
      const sl = document.getElementById('speed-slider');
      if (sl) sl.value = String(fullSpeed);
      const rb = document.getElementById('rotate-btn');
      if (rb) rb.classList.remove('active');
    } catch (e) {}
  }
  window.addEventListener('load', function () { setTimeout(apply, 700); });
  window.addEventListener('message', function (e) {
    if (e.origin !== location.origin) return;
    const d = e.data;
    if (!d || d.type !== 'mp-galaxy') return;
    if (typeof d.speed === 'number') fullSpeed = Math.max(0.1, Math.min(20, d.speed));
    if (typeof d.playing === 'boolean') { try { setSpeed(d.playing ? fullSpeed : 0); } catch (err) {} }
    if (d.reset) apply();
  });
  window.__galaxyEmbed = { apply: apply };
})();
