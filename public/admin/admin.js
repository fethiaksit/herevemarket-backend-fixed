/* ==========================================================================
   HER EVE MARKET — MERKEZİ ADMİN ÇEKİRDEK MODÜLÜ (FAZ 02.1)
   - Staging / Production Prefix İzolasyonu (/staging/... vs /...)
   - İzole Token & Refresh Token Yönetimi
   - Otomatik 401 Token Yenileme (Refresh Rotation)
   - Ortak Daraltılabilir Sol Sidebar & Üst Header
   - Toast Bildirimleri, Modal & Tema (Açık/Koyu) Sistemi
   - Mobil Uygulama ile Uyumlu Kategori Görsel Eşleştirici
   ========================================================================== */

(function () {
  "use strict";

  /* ---------------- STAGING & PREFIX ISOLATION ---------------- */

  function detectBasePrefix() {
    const pathname = window.location.pathname || "";
    const adminIdx = pathname.indexOf("/admin");
    if (adminIdx > 0) {
      return pathname.slice(0, adminIdx).replace(/\/+$/, "");
    }
    if (pathname === "/staging" || pathname.startsWith("/staging/")) {
      return "/staging";
    }
    return "";
  }

  const BASE_PREFIX = detectBasePrefix();
  const IS_STAGING =
    BASE_PREFIX.toLowerCase().includes("staging") ||
    window.location.hostname.toLowerCase().startsWith("staging.");

  const TOKEN_KEY = IS_STAGING ? "hm_staging_admin_token" : "admin_token";
  const REFRESH_TOKEN_KEY = IS_STAGING
    ? "hm_staging_admin_refresh_token"
    : "hm_admin_refresh_token";
  const THEME_KEY = "hm_admin_theme";
  const SIDEBAR_COLLAPSED_KEY = "hm_admin_sidebar_collapsed";

  function resolveAppUrl(path) {
    if (!path) return BASE_PREFIX || "/";
    const str = String(path);
    if (
      str.startsWith("http://") ||
      str.startsWith("https://") ||
      str.startsWith("data:") ||
      str.startsWith("blob:")
    ) {
      return str;
    }
    const normalized = str.startsWith("/") ? str : "/" + str;
    if (
      BASE_PREFIX &&
      (normalized === BASE_PREFIX || normalized.startsWith(BASE_PREFIX + "/"))
    ) {
      return normalized;
    }
    return BASE_PREFIX + normalized;
  }

  function resolvePublicAssetUrl(relPath) {
    if (!relPath) return "";
    const trimmed = String(relPath).trim();
    if (!trimmed) return "";
    if (
      trimmed.startsWith("http://") ||
      trimmed.startsWith("https://") ||
      trimmed.startsWith("data:") ||
      trimmed.startsWith("blob:")
    ) {
      return trimmed;
    }
    const cleaned = trimmed.replace(/^\/+/, "");
    if (cleaned.startsWith("public/")) {
      return resolveAppUrl("/" + cleaned);
    }
    return resolveAppUrl("/public/" + cleaned);
  }

  // Intercept window.fetch so any root-relative "/admin/...", "/auth/...", "/products...", "/categories...", "/public/..."
  // automatically stays inside BASE_PREFIX (e.g. "/staging/admin/api/...") and NEVER leaks to production!
  const nativeFetch = window.fetch.bind(window);
  let refreshPromise = null;

  function shouldPrefixUrl(urlStr) {
    if (!urlStr || typeof urlStr !== "string") return false;
    if (!BASE_PREFIX) return false;
    if (urlStr.startsWith(BASE_PREFIX + "/") || urlStr === BASE_PREFIX) {
      return false;
    }
    return (
      urlStr.startsWith("/admin") ||
      urlStr.startsWith("/auth") ||
      urlStr.startsWith("/products") ||
      urlStr.startsWith("/categories") ||
      urlStr.startsWith("/orders") ||
      urlStr.startsWith("/courier") ||
      urlStr.startsWith("/user") ||
      urlStr.startsWith("/sliders") ||
      urlStr.startsWith("/campaigns") ||
      urlStr.startsWith("/coupons") ||
      urlStr.startsWith("/pricing") ||
      urlStr.startsWith("/public") ||
      urlStr.startsWith("/health") ||
      urlStr.startsWith("/ready")
    );
  }

  async function tryRefreshAdminToken() {
    const refreshToken = getRefreshToken();
    if (!refreshToken) return null;

    if (refreshPromise) return refreshPromise;

    refreshPromise = (async () => {
      try {
        const res = await nativeFetch(resolveAppUrl("/auth/refresh"), {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ refreshToken }),
        });
        if (!res.ok) {
          clearToken();
          return null;
        }
        const data = await res.json().catch(() => null);
        const newAccess = data && (data.accessToken || data.token);
        const newRefresh = data && data.refreshToken;
        if (newAccess) {
          setToken(newAccess, newRefresh);
          return newAccess;
        }
        clearToken();
        return null;
      } catch {
        return null;
      } finally {
        refreshPromise = null;
      }
    })();

    return refreshPromise;
  }

  window.fetch = async function (input, init) {
    let url = input;
    if (typeof input === "string" && shouldPrefixUrl(input)) {
      url = resolveAppUrl(input);
    } else if (
      typeof input === "string" &&
      input.startsWith("https://api.herevemarket.com/") &&
      !input.startsWith("https://api.herevemarket.com/staging/") &&
      IS_STAGING
    ) {
      // Prevent any hardcoded production URL from leaking in staging
      url = input.replace(
        "https://api.herevemarket.com/",
        resolveAppUrl("/")
      );
    }

    let res = await nativeFetch(url, init);

    // Automatic transparent token refresh on 401 for protected /admin/api requests
    const reqUrlStr = typeof url === "string" ? url : (url && url.url) || "";
    if (
      res.status === 401 &&
      reqUrlStr.includes("/admin/api/") &&
      getRefreshToken() &&
      !(init && init._retriedAfterRefresh)
    ) {
      const refreshedToken = await tryRefreshAdminToken();
      if (refreshedToken) {
        const retryInit = Object.assign({}, init, { _retriedAfterRefresh: true });
        const headers = new Headers(retryInit.headers || {});
        headers.set("Authorization", "Bearer " + refreshedToken);
        retryInit.headers = headers;
        res = await nativeFetch(url, retryInit);
      }
    }

    return res;
  };

  /* ---------------- TOKEN MANAGEMENT ---------------- */

  function getToken() {
    return localStorage.getItem(TOKEN_KEY);
  }

  function getRefreshToken() {
    return localStorage.getItem(REFRESH_TOKEN_KEY);
  }

  function setToken(token, refreshToken) {
    if (token) {
      localStorage.setItem(TOKEN_KEY, token);
    }
    if (refreshToken) {
      localStorage.setItem(REFRESH_TOKEN_KEY, refreshToken);
    }
  }

  function clearToken() {
    localStorage.removeItem(TOKEN_KEY);
    localStorage.removeItem(REFRESH_TOKEN_KEY);
  }

  /* ---------------- REDIRECTS & AUTH GUARDS ---------------- */

  function redirectToLogin() {
    window.location.replace(resolveAppUrl("/admin/login"));
  }

  function redirectToDashboard() {
    window.location.replace(resolveAppUrl("/admin/dashboard"));
  }

  function redirectToCategories() {
    window.location.replace(resolveAppUrl("/admin/dashboard"));
  }

  function isLoginPath() {
    const p = window.location.pathname || "";
    return p === "/admin/login" || p.endsWith("/admin/login");
  }

  function redirectIfAuthenticated() {
    const token = getToken();
    if (!token) return;
    if (isLoginPath()) {
      redirectToDashboard();
    }
  }

  function requireAuth() {
    const token = getToken();
    if (!token) {
      redirectToLogin();
    }
  }

  /* ---------------- HTTP & AUTH HELPERS ---------------- */

  function authHeaders() {
    return {
      "Content-Type": "application/json",
      Authorization: "Bearer " + getToken(),
    };
  }

  function authHeadersMultipart() {
    return {
      Authorization: "Bearer " + getToken(),
    };
  }

  async function safeJson(res) {
    try {
      return await res.json();
    } catch {
      return null;
    }
  }

  function getId(obj) {
    return obj && (obj._id || obj.id) ? obj._id || obj.id : null;
  }

  function handleUnauthorized(res) {
    if (res && res.status === 401) {
      clearToken();
      redirectToLogin();
      return true;
    }
    return false;
  }

  async function apiFetch(url, options = {}) {
    const opts = { ...options };
    const isFormData = typeof FormData !== "undefined" && opts.body instanceof FormData;
    const baseHdrs = isFormData ? authHeadersMultipart() : authHeaders();
    opts.headers = {
      ...baseHdrs,
      ...(opts.headers || {}),
    };
    if (isFormData && opts.headers["Content-Type"]) {
      delete opts.headers["Content-Type"];
    }
    const res = await window.fetch(url, opts);
    if (handleUnauthorized(res)) {
      throw new Error("Oturum süresi doldu, lütfen tekrar giriş yapın.");
    }
    const payload = await safeJson(res);
    if (!res.ok) {
      const errMsg =
        (payload && (payload.message || payload.error)) ||
        `İstek başarısız oldu (${res.status})`;
      throw new Error(errMsg);
    }
    return payload;
  }

  function setText(id, text) {
    const el = document.getElementById(id);
    if (el) el.innerText = text || "";
  }

  async function logout() {
    const refreshToken = getRefreshToken();
    clearToken();
    try {
      await nativeFetch(resolveAppUrl("/auth/logout"), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ refreshToken: refreshToken || "" }),
      });
    } catch {
      // ignore network error on logout
    }
    redirectToLogin();
  }

  /* ---------------- TOAST NOTIFICATION SYSTEM ---------------- */

  function ensureToastContainer() {
    let container = document.getElementById("hmToastContainer");
    if (!container) {
      container = document.createElement("div");
      container.id = "hmToastContainer";
      container.className = "hm-toast-container";
      document.body.appendChild(container);
    }
    return container;
  }

  function showToast(message, type = "success", title = "") {
    if (!document.body) return;
    const container = ensureToastContainer();
    const toast = document.createElement("div");
    const safeType = ["success", "error", "warning", "info"].includes(type)
      ? type
      : "info";
    toast.className = `hm-toast is-${safeType}`;

    const defaultTitles = {
      success: "İşlem Başarılı",
      error: "Hata Oluştu",
      warning: "Uyarı",
      info: "Bilgi",
    };

    const heading = title || defaultTitles[safeType];
    toast.innerHTML = `
      <div>
        <div class="hm-toast-title">${escapeHtml(heading)}</div>
        <div class="hm-toast-msg">${escapeHtml(String(message || ""))}</div>
      </div>
      <button type="button" class="small ghost" style="padding:2px 6px;border:none;" aria-label="Kapat">✕</button>
    `;

    const closeBtn = toast.querySelector("button");
    const removeToast = () => {
      if (toast.parentNode) toast.parentNode.removeChild(toast);
    };
    if (closeBtn) closeBtn.addEventListener("click", removeToast);

    container.appendChild(toast);
    window.setTimeout(removeToast, 4200);
  }

  function escapeHtml(str) {
    return String(str ?? "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function formatTRY(value) {
    const num = Number(value);
    if (!Number.isFinite(num)) return "₺0,00";
    return num.toLocaleString("tr-TR", {
      style: "currency",
      currency: "TRY",
      minimumFractionDigits: 2,
      maximumFractionDigits: 2,
    });
  }

  /* ---------------- CATEGORY VISUAL MATCHER (MOBILE PARITY) ---------------- */

  function getCategoryVisualMeta(name, customImagePath) {
    if (customImagePath && String(customImagePath).trim()) {
      return {
        imageUrl: resolvePublicAssetUrl(customImagePath),
        tint: "#14532D",
        bg: "#DCFCE7",
      };
    }
    const lower = String(name || "").toLowerCase();
    const baseAsset = "/public/admin/assets/categories/";

    if (lower.includes("çay") || lower.includes("kahve")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_caylar_kahveler.webp"), tint: "#78350F", bg: "#FEF3C7" };
    }
    if (lower.includes("bebek")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_bebek.webp"), tint: "#DB2777", bg: "#FCE7F3" };
    }
    if (lower.includes("et") || lower.includes("tavuk") || lower.includes("balık")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_et_tavuk_balik.webp"), tint: "#B91C1C", bg: "#FEE2E2" };
    }
    if (lower.includes("ev") || lower.includes("mutfak")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_ev_mutfak.webp"), tint: "#0F766E", bg: "#CCFBF1" };
    }
    if (lower.includes("hırdavat") || lower.includes("züccaciye")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_hirdavat_zuccaciye.webp"), tint: "#475569", bg: "#F1F5F9" };
    }
    if (lower.includes("kağıt")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_kagit_urunleri.webp"), tint: "#0284C7", bg: "#E0F2FE" };
    }
    if (lower.includes("kasa")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_kasa_onu.webp"), tint: "#B45309", bg: "#FEF3C7" };
    }
    if (lower.includes("teknoloji") || lower.includes("elektronik")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_teknoloji.webp"), tint: "#2563EB", bg: "#DBEAFE" };
    }
    if (lower.includes("tüp")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_tup.webp"), tint: "#1D4ED8", bg: "#DBEAFE" };
    }
    if (lower.includes("süt") || lower.includes("peynir") || lower.includes("yoğurt")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_sut_urunleri.webp"), tint: "#0284C7", bg: "#E0F2FE" };
    }
    if (lower.includes("kahvaltı") || lower.includes("zeytin") || lower.includes("bal")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_kahvaltilik.webp"), tint: "#D97706", bg: "#FEF3C7" };
    }
    if (lower.includes("içecek") || lower.includes("su")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_icecek.webp"), tint: "#0369A1", bg: "#E0F2FE" };
    }
    if (lower.includes("bakliyat") || lower.includes("mercimek") || lower.includes("bulgur")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_bakliyat.webp"), tint: "#15803D", bg: "#DCFCE7" };
    }
    if (lower.includes("unlu") || lower.includes("ekmek") || lower.includes("fırın")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_unlu_mamuller.webp"), tint: "#B45309", bg: "#FEF3C7" };
    }
    if (lower.includes("şarküteri") || lower.includes("sucuk") || lower.includes("salam")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_sarkuteri.webp"), tint: "#B91C1C", bg: "#FEE2E2" };
    }
    if (lower.includes("dondurma")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_dondurma.webp"), tint: "#DB2777", bg: "#FCE7F3" };
    }
    if (lower.includes("dondurulmuş")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_dondurulmus_gida.webp"), tint: "#0284C7", bg: "#E0F2FE" };
    }
    if (lower.includes("temel") || lower.includes("gıda") || lower.includes("yağ")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_temel_gida.webp"), tint: "#14532D", bg: "#DCFCE7" };
    }
    if (lower.includes("atıştırmalık") || lower.includes("çikolata") || lower.includes("bisküvi")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_atistirmalik.webp"), tint: "#B45309", bg: "#FEF3C7" };
    }
    if (lower.includes("temizlik") || lower.includes("deterjan")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_temizlik.webp"), tint: "#7C3AED", bg: "#EDE9FE" };
    }
    if (lower.includes("kişisel") || lower.includes("bakım")) {
      return { imageUrl: resolveAppUrl(baseAsset + "cat_kisisel_bakim.webp"), tint: "#DB2777", bg: "#FCE7F3" };
    }
    return {
      imageUrl: resolveAppUrl("/public/admin/assets/logo.png"),
      tint: "#14532D",
      bg: "#DCFCE7",
    };
  }

  /* ---------------- THEME & SHARED SIDEBAR SHELL ---------------- */

  function applySavedTheme() {
    const saved = localStorage.getItem(THEME_KEY) || "light";
    if (saved === "dark") {
      document.documentElement.setAttribute("data-theme", "dark");
    } else {
      document.documentElement.removeAttribute("data-theme");
    }
    updateThemeButtons(saved);
  }

  function toggleTheme() {
    const current =
      document.documentElement.getAttribute("data-theme") === "dark"
        ? "dark"
        : "light";
    const next = current === "dark" ? "light" : "dark";
    localStorage.setItem(THEME_KEY, next);
    applySavedTheme();
  }

  function updateThemeButtons(theme) {
    document.querySelectorAll("[data-hm-theme-toggle]").forEach((btn) => {
      btn.innerHTML =
        theme === "dark"
          ? `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="5"/><path d="M12 1v2M12 21v2M4.22 4.22l1.42 1.42M18.36 18.36l1.42 1.42M1 12h2M21 12h2M4.22 19.78l1.42-1.42M18.36 5.64l1.42-1.42"/></svg><span>Açık Tema</span>`
          : `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/></svg><span>Koyu Tema</span>`;
    });
  }

  function rewriteStaticPrefixAttributes() {
    if (!BASE_PREFIX) return;
    document.querySelectorAll("a[href], img[src], link[href]").forEach((node) => {
      if (node.hasAttribute("href")) {
        const href = node.getAttribute("href");
        if (shouldPrefixUrl(href)) {
          node.setAttribute("href", resolveAppUrl(href));
        }
      }
      if (node.hasAttribute("src")) {
        const src = node.getAttribute("src");
        if (shouldPrefixUrl(src)) {
          node.setAttribute("src", resolveAppUrl(src));
        }
      }
    });
  }

  function initAdminShell() {
    applySavedTheme();
    rewriteStaticPrefixAttributes();

    const shell = document.querySelector(".hm-app-shell");
    if (!shell) {
      bindLogout();
      return;
    }

    // Restore sidebar collapsed state
    if (localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === "1") {
      shell.classList.add("sidebar-collapsed");
    }

    // Bind collapse toggle
    document.querySelectorAll("[data-hm-sidebar-toggle]").forEach((btn) => {
      btn.addEventListener("click", () => {
        shell.classList.toggle("sidebar-collapsed");
        const isCollapsed = shell.classList.contains("sidebar-collapsed");
        localStorage.setItem(SIDEBAR_COLLAPSED_KEY, isCollapsed ? "1" : "0");
      });
    });

    // Bind mobile drawer toggle
    document.querySelectorAll("[data-hm-mobile-menu]").forEach((btn) => {
      btn.addEventListener("click", () => {
        shell.classList.toggle("mobile-sidebar-open");
      });
    });

    const overlay = document.querySelector(".hm-sidebar-overlay");
    if (overlay) {
      overlay.addEventListener("click", () => {
        shell.classList.remove("mobile-sidebar-open");
      });
    }

    // Bind theme toggle
    document.querySelectorAll("[data-hm-theme-toggle]").forEach((btn) => {
      btn.addEventListener("click", toggleTheme);
    });

    // Update environment badge in sidebar
    const envBadge = document.getElementById("hmEnvIndicator");
    const envText = document.getElementById("hmEnvText");
    if (envBadge && envText) {
      if (IS_STAGING) {
        envBadge.classList.add("is-staging");
        envText.textContent = "STAGING ORTAMI (İzole)";
      } else if (!envBadge.classList.contains("is-staging")) {
        envText.textContent = "Her Eve Market Yönetim";
      }
    }

    // Highlight active nav item based on pathname + search/hash
    highlightActiveSidebarItem();

    // Prevent clicking disabled/planned modules and show clear informative toast
    document.querySelectorAll(".hm-nav-item.is-disabled").forEach((item) => {
      item.addEventListener("click", (e) => {
        e.preventDefault();
        const modName = item.getAttribute("data-module-name") || "Bu modül";
        showToast(
          `${modName} modülü için backend API uç noktası henüz aktif değildir. Mevcut fazda yalnızca gerçek backend desteği olan modüller açıktır.`,
          "warning",
          "Geliştirme Aşamasında"
        );
      });
    });

    bindLogout();
  }

  function highlightActiveSidebarItem() {
    const pathname = window.location.pathname || "";
    const viewParam = new URLSearchParams(window.location.search).get("view") || "";

    document.querySelectorAll(".hm-nav-item[data-nav-key]").forEach((item) => {
      item.classList.remove("active");
      const key = item.getAttribute("data-nav-key");

      if (
        key === "dashboard" &&
        (pathname.endsWith("/admin") || pathname.endsWith("/admin/dashboard"))
      ) {
        item.classList.add("active");
      } else if (key === "orders" && pathname.endsWith("/admin/orders")) {
        item.classList.add("active");
      } else if (key === "couriers" && pathname.endsWith("/admin/couriers")) {
        item.classList.add("active");
      } else if (key === "deliveries" && pathname.endsWith("/admin/deliveries")) {
        item.classList.add("active");
      } else if (key === "categories" && pathname.endsWith("/admin/categories")) {
        item.classList.add("active");
      } else if (key === "images" && pathname.endsWith("/admin/images")) {
        item.classList.add("active");
      } else if (key === "sliders" && pathname.endsWith("/admin/sliders")) {
        item.classList.add("active");
      } else if (key === "campaigns" && pathname.endsWith("/admin/campaigns")) {
        item.classList.add("active");
      } else if (key === "notifications" && pathname.endsWith("/admin/notifications")) {
        item.classList.add("active");
      } else if (key === "coupons" && pathname.endsWith("/admin/coupons")) {
        item.classList.add("active");
      } else if (key === "customers" && pathname.endsWith("/admin/customers")) {
        item.classList.add("active");
      } else if (key === "reports" && pathname.endsWith("/admin/reports")) {
        item.classList.add("active");
      } else if (pathname.endsWith("/admin/products")) {
        if (key === "stock" && viewParam === "stock") {
          item.classList.add("active");
        } else if (key === "pricing" && viewParam === "pricing") {
          item.classList.add("active");
        } else if (key === "campaigns" && viewParam === "campaigns") {
          item.classList.add("active");
        } else if (key === "products" && !viewParam) {
          item.classList.add("active");
        }
      }
    });
  }

  function bindLogout() {
    document
      .querySelectorAll("#logoutButton, [data-hm-logout]")
      .forEach((btn) => {
        btn.addEventListener("click", (e) => {
          e.preventDefault();
          logout();
        });
      });
  }

  document.addEventListener("DOMContentLoaded", initAdminShell);

  /* ---------------- GLOBAL EXPORTS ---------------- */

  window.HM_ADMIN = {
    BASE_PREFIX,
    IS_STAGING,
    TOKEN_KEY,
    REFRESH_TOKEN_KEY,
    resolveAppUrl,
    resolvePublicAssetUrl,
    getCategoryVisualMeta,
    showToast,
    escapeHtml,
    formatTRY,
    toggleTheme,
    highlightActiveSidebarItem,
  };

  window.getToken = getToken;
  window.getRefreshToken = getRefreshToken;
  window.setToken = setToken;
  window.clearToken = clearToken;
  window.redirectToLogin = redirectToLogin;
  window.redirectToDashboard = redirectToDashboard;
  window.redirectToCategories = redirectToCategories;
  window.redirectIfAuthenticated = redirectIfAuthenticated;
  window.requireAuth = requireAuth;
  window.authHeaders = authHeaders;
  window.authHeadersMultipart = authHeadersMultipart;
  window.safeJson = safeJson;
  window.getId = getId;
  window.handleUnauthorized = handleUnauthorized;
  window.apiFetch = apiFetch;
  window.setText = setText;
  window.logout = logout;
  window.showToast = showToast;
})();
