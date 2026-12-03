(() => {
  'use strict';

  const doc = document.documentElement;
  const REPO = 'Kifoks/dotctl';
  const THEME_KEY = 'dotctl-theme';
  const COPY_RESET_MS = 1600;

  /* ------------------------------------------------------------- theme */

  const media = window.matchMedia('(prefers-color-scheme: dark)');
  const themeToggle = document.querySelector('[data-theme-toggle]');
  const themeMeta = document.querySelector('meta[name="theme-color"]');

  const currentTheme = () => doc.dataset.theme || (media.matches ? 'dark' : 'light');

  function paintThemeUI() {
    if (!themeToggle) return;
    const next = currentTheme() === 'dark' ? 'light' : 'dark';
    themeToggle.setAttribute('aria-label', `Switch to ${next} theme`);
    themeToggle.setAttribute('title', `Switch to ${next} theme`);
    if (themeMeta) {
      themeMeta.setAttribute('content', getComputedStyle(document.body).backgroundColor);
    }
  }

  if (themeToggle) {
    themeToggle.addEventListener('click', () => {
      const next = currentTheme() === 'dark' ? 'light' : 'dark';
      doc.dataset.theme = next;
      try {
        localStorage.setItem(THEME_KEY, next);
      } catch (e) {
        /* storage can be unavailable in private windows */
      }
      paintThemeUI();
    });

    media.addEventListener('change', () => {
      if (!doc.dataset.theme) paintThemeUI();
    });
  }

  paintThemeUI();

  /* -------------------------------------------------------- mobile menu */

  const menuButton = document.querySelector('[data-menu-toggle]');
  const mobileNav = document.getElementById('mobile-nav');

  function setMenu(open) {
    if (!menuButton || !mobileNav) return;
    menuButton.setAttribute('aria-expanded', String(open));
    menuButton.setAttribute('aria-label', open ? 'Close menu' : 'Open menu');
    mobileNav.hidden = !open;
  }

  if (menuButton && mobileNav) {
    menuButton.addEventListener('click', () => {
      setMenu(menuButton.getAttribute('aria-expanded') !== 'true');
    });

    mobileNav.addEventListener('click', (event) => {
      if (event.target.closest('a')) setMenu(false);
    });

    document.addEventListener('keydown', (event) => {
      if (event.key === 'Escape' && menuButton.getAttribute('aria-expanded') === 'true') {
        setMenu(false);
        menuButton.focus();
      }
    });

    window.matchMedia('(min-width: 981px)').addEventListener('change', (event) => {
      if (event.matches) setMenu(false);
    });
  }

  /* ------------------------------------------------------------- copy */

  function fallbackCopy(text) {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.top = '-1000px';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    document.execCommand('copy');
    area.remove();
  }

  async function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return;
    }
    fallbackCopy(text);
  }

  document.addEventListener('click', (event) => {
    const button = event.target.closest('[data-copy]');
    if (!button) return;

    const scope = button.closest('.cmd, .code-card');
    const code = scope && scope.querySelector('code');
    if (!code) return;

    copyText(code.textContent.trim())
      .then(() => {
        if (!button.dataset.label) button.dataset.label = button.textContent;
        if (!button.dataset.ariaLabel) button.dataset.ariaLabel = button.getAttribute('aria-label') || '';
        button.textContent = 'Copied';
        button.setAttribute('aria-label', 'Copied');
        button.dataset.copied = 'true';
        window.clearTimeout(button.copyTimer);
        button.copyTimer = window.setTimeout(() => {
          button.textContent = button.dataset.label;
          if (button.dataset.ariaLabel) {
            button.setAttribute('aria-label', button.dataset.ariaLabel);
          } else {
            button.removeAttribute('aria-label');
          }
          delete button.dataset.copied;
        }, COPY_RESET_MS);
      })
      .catch(() => {
        /* clipboard blocked: leave the button unchanged */
      });
  });

  /* ---------------------------------------------------------- terminal */

  const tabList = document.querySelector('[data-tabs]');

  if (tabList) {
    const tabs = Array.from(tabList.querySelectorAll('[role="tab"]'));
    const panels = tabs.map((tab) => document.getElementById(tab.getAttribute('aria-controls')));

    const select = (index, focus) => {
      tabs.forEach((tab, i) => {
        const selected = i === index;
        tab.setAttribute('aria-selected', String(selected));
        tab.tabIndex = selected ? 0 : -1;
        if (panels[i]) panels[i].hidden = !selected;
      });
      if (focus) tabs[index].focus();
    };

    tabs.forEach((tab, index) => {
      tab.addEventListener('click', () => select(index, false));
      tab.addEventListener('keydown', (event) => {
        let next = null;
        if (event.key === 'ArrowRight') next = (index + 1) % tabs.length;
        else if (event.key === 'ArrowLeft') next = (index - 1 + tabs.length) % tabs.length;
        else if (event.key === 'Home') next = 0;
        else if (event.key === 'End') next = tabs.length - 1;
        if (next === null) return;
        event.preventDefault();
        select(next, true);
      });
    });

    select(0, false);
  }

  /* -------------------------------------------------------- downloads */

  const primary = document.querySelector('[data-dl-primary]');
  const primaryLabel = document.querySelector('[data-dl-label]');
  const assetLinks = Array.from(document.querySelectorAll('[data-asset]'));

  function detectPlatform() {
    const ua = navigator.userAgent || '';
    const platformName = (navigator.userAgentData && navigator.userAgentData.platform) || navigator.platform || '';
    const haystack = `${ua} ${platformName}`;
    const arch = /arm64|aarch64|armv8/i.test(haystack) ? 'arm64' : 'amd64';

    if (/windows|win32|win64|winnt/i.test(haystack)) return { os: 'windows', arch };
    if (/linux|x11|ubuntu|debian|fedora/i.test(haystack)) return { os: 'linux', arch };
    if (/mac|darwin|iphone|ipad/i.test(haystack)) return { os: 'mac', arch };
    return { os: 'other', arch };
  }

  const platform = detectPlatform();
  const labels = {
    windows: 'Download for Windows',
    linux: 'Download for Linux',
    mac: 'View releases',
  };

  if (primaryLabel) primaryLabel.textContent = labels[platform.os] || 'Download dotctl';

  function assetURL(assets, filename) {
    const escaped = filename.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const pattern = new RegExp(`_${escaped}$`, 'i');
    const match = assets.find((asset) => asset.name && pattern.test(asset.name));
    return match && match.browser_download_url ? match.browser_download_url : null;
  }

  async function enhanceDownloads() {
    try {
      // The releases list includes pre-releases; /releases/latest excludes them.
      const response = await fetch(`https://api.github.com/repos/${REPO}/releases?per_page=5`, {
        headers: { Accept: 'application/vnd.github+json' },
      });
      if (!response.ok) return;

      const releases = await response.json();
      if (!Array.isArray(releases)) return;

      const release = releases.find((candidate) => !candidate.draft);
      if (!release) return;

      const assets = Array.isArray(release.assets) ? release.assets : [];

      if (release.tag_name) {
        document.querySelectorAll('[data-version]').forEach((element) => {
          element.textContent = release.tag_name;
        });
      }

      assetLinks.forEach((link) => {
        const url = assetURL(assets, link.dataset.asset);
        if (url) link.href = url;
      });

      if (primary && (platform.os === 'windows' || platform.os === 'linux')) {
        const extension = platform.os === 'windows' ? 'zip' : 'tar.gz';
        const url = assetURL(assets, `${platform.os}_${platform.arch}.${extension}`);
        if (url) primary.href = url;
      }
    } catch (e) {
      /* offline or rate-limited: the buttons keep pointing at Releases */
    }
  }

  enhanceDownloads();

  /* --------------------------------------------------------------- misc */

  document.querySelectorAll('[data-year]').forEach((element) => {
    element.textContent = String(new Date().getFullYear());
  });
})();
