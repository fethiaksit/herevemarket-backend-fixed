requireAuth();

let auditItems = [];
let failedProductIds = [];

function el(id) {
  return document.getElementById(id);
}

function setStatus(msg) {
  const node = el("aiStatusMessage");
  if (node) node.textContent = msg || "";
}

function buildImgSrc(relPath) {
  if (!relPath) return "";
  if (relPath.startsWith("http://") || relPath.startsWith("https://")) return relPath;
  return "/public/" + String(relPath).replace(/^\/+/, "");
}

async function loadImageAudit() {
  const filter = el("statusFilter")?.value || "missing";
  setStatus("Görsel denetim verileri yükleniyor...");

  try {
    const res = await fetch("/admin/api/images/audit?status=" + encodeURIComponent(filter), {
      headers: authHeaders(),
    });
    if (handleUnauthorized(res)) return;
    const payload = await safeJson(res);
    if (!res.ok) {
      setStatus("Hata: " + (payload?.error || "Denetim verisi alınamadı"));
      return;
    }

    const s = payload.summary || {};
    auditItems = Array.isArray(payload.items) ? payload.items : [];

    el("statTotal").textContent = String(s.totalProducts ?? 0);
    el("statMissing").textContent = String(s.missingImages ?? 0);
    el("statBroken").textContent = String(s.brokenImages ?? 0);
    el("statGenerated").textContent = String(s.aiGeneratedCount ?? 0);
    el("statPendingReview").textContent = String(s.pendingReviewCount ?? 0);
    el("statCost").textContent =
      "$" + Number(s.estimatedRemainingUSD || 0).toFixed(2) +
      " / $" + Number(s.realizedCostUSD || 0).toFixed(2);

    renderAuditTable(auditItems);
    setStatus(
      `${auditItems.length} ürün listeleniyor. (Kalan eksik/bozuk: ${(s.missingImages || 0) + (s.brokenImages || 0)})`
    );
  } catch (err) {
    console.error("AI image audit error:", err);
    setStatus("Ağ hatası oluştu.");
  }
}

function renderAuditTable(items) {
  const tbody = document.querySelector("#aiImagesTable tbody");
  if (!tbody) return;
  tbody.innerHTML = "";

  if (!items.length) {
    const tr = document.createElement("tr");
    tr.innerHTML = `<td colspan="5" class="muted">Bu filtreye uygun ürün bulunamadı.</td>`;
    tbody.appendChild(tr);
    return;
  }

  items.forEach((item) => {
    const tr = document.createElement("tr");
    const badgeClass =
      item.issueType === "missing"
        ? "badge-missing"
        : item.issueType === "broken"
        ? "badge-broken"
        : item.issueType === "pending_review"
        ? "badge-review"
        : "badge-ok";
    const badgeLabel =
      item.issueType === "missing"
        ? "Görsel Yok"
        : item.issueType === "broken"
        ? "Bozuk Görsel"
        : item.issueType === "pending_review"
        ? "Onay Bekliyor"
        : "Aktif Görsel";

    const modeLabel =
      item.aiImageMode === "verified_brand"
        ? "Doğrulanmış Marka"
        : "Temsili / İncelemeye Ayrıldı";

    const currentImgHtml = item.imagePath
      ? `<img class="thumb-img" src="${buildImgSrc(item.imagePath)}" alt="Mevcut" title="Mevcut Görsel">`
      : `<span class="muted">Yok</span>`;

    const candidateImgHtml = item.aiImageCandidatePath
      ? `<img class="thumb-img" style="border-color:#2563eb;" src="${buildImgSrc(item.aiImageCandidatePath)}" alt="AI Aday" title="AI Önizleme">`
      : "";

    tr.innerHTML = `
      <td>
        <strong>${item.name || "-"}</strong><br>
        <span class="muted">ID: ${item.id} | Barkod: ${item.barcode || "-"}</span>
      </td>
      <td>
        ${item.brand || "-"}<br>
        <span class="muted">${(item.category || []).join(", ")}</span>
      </td>
      <td>
        <span class="badge ${badgeClass}">${badgeLabel}</span><br>
        <span class="muted" style="font-size:11px;">${modeLabel}</span>
      </td>
      <td>
        <div class="thumb-pair">
          ${currentImgHtml}
          ${candidateImgHtml}
        </div>
      </td>
      <td>
        <div class="action-group">
          <button type="button" class="small btn-gen" data-id="${item.id}">
            ${item.aiImageCandidatePath ? "Yeniden Oluştur" : "AI ile Oluştur"}
          </button>
          ${
            item.aiImageCandidatePath
              ? `<button type="button" class="small btn-approve" data-id="${item.id}">Onayla & Kaydet</button>`
              : ""
          }
          ${
            item.originalImagePath || item.aiImageStatus === "approved"
              ? `<button type="button" class="small danger btn-revert" data-id="${item.id}">Orijinale Dön</button>`
              : ""
          }
        </div>
      </td>
    `;

    tr.querySelector(".btn-gen")?.addEventListener("click", () => generateSingleAIImage(item.id));
    tr.querySelector(".btn-approve")?.addEventListener("click", () => approveAIImage(item.id));
    tr.querySelector(".btn-revert")?.addEventListener("click", () => revertAIImage(item.id));
    tbody.appendChild(tr);
  });
}

async function generateSingleAIImage(productId, silent = false) {
  if (!silent) setStatus(`Ürün (${productId}) için AI görsel üretiliyor...`);
  try {
    const res = await fetch(`/admin/api/products/${productId}/ai-image/generate`, {
      method: "POST",
      headers: authHeaders(),
    });
    if (handleUnauthorized(res)) return false;
    const payload = await safeJson(res);
    if (!res.ok) {
      if (!silent) alert(payload?.message || payload?.error || "AI görsel üretilemedi");
      return false;
    }
    if (!silent) {
      await loadImageAudit();
    }
    return true;
  } catch (err) {
    if (!silent) alert("Ağ hatası oluştu.");
    return false;
  }
}

async function approveAIImage(productId) {
  setStatus(`Ürün (${productId}) AI görseli onaylanıyor...`);
  const res = await fetch(`/admin/api/products/${productId}/ai-image/approve`, {
    method: "POST",
    headers: authHeaders(),
  });
  if (handleUnauthorized(res)) return;
  const payload = await safeJson(res);
  if (!res.ok) {
    alert(payload?.error || "Onaylama başarısız");
    return;
  }
  await loadImageAudit();
}

async function revertAIImage(productId) {
  if (!confirm("Orijinal ürün görseline geri dönmek istiyor musunuz?")) return;
  const res = await fetch(`/admin/api/products/${productId}/ai-image/revert`, {
    method: "POST",
    headers: authHeaders(),
  });
  if (handleUnauthorized(res)) return;
  const payload = await safeJson(res);
  if (!res.ok) {
    alert(payload?.error || "Geri alma başarısız");
    return;
  }
  await loadImageAudit();
}

async function runBatchGeneration(targetIds) {
  if (!targetIds.length) {
    alert("İşlenecek ürün bulunamadı.");
    return;
  }
  const estCost = (targetIds.length * 0.04).toFixed(2);
  if (
    !confirm(
      `${targetIds.length} ürün için yapay zeka görsel üretimi başlatılacak.\nTahmini API Maliyeti: $${estCost} USD.\nOnaylıyor musunuz?`
    )
  ) {
    return;
  }

  const box = el("batchProgressBox");
  const bar = el("batchProgressBar");
  const nums = el("batchProgressNumbers");
  if (box) box.style.display = "block";

  failedProductIds = [];
  let done = 0;

  for (const id of targetIds) {
    if (nums) nums.textContent = `${done} / ${targetIds.length}`;
    const ok = await generateSingleAIImage(id, true);
    if (!ok) {
      failedProductIds.push(id);
    }
    done++;
    if (nums) nums.textContent = `${done} / ${targetIds.length}`;
    if (bar) bar.style.width = `${Math.round((done / targetIds.length) * 100)}%`;
  }

  const retryBtn = el("btnRetryFailed");
  if (retryBtn) {
    retryBtn.style.display = failedProductIds.length > 0 ? "inline-block" : "none";
    retryBtn.textContent = `Başarısız İşlemleri Yeniden Dene (${failedProductIds.length})`;
  }

  await loadImageAudit();
}

el("statusFilter")?.addEventListener("change", loadImageAudit);
el("btnRefreshAudit")?.addEventListener("click", loadImageAudit);
el("btnBatchGenerate")?.addEventListener("click", () => {
  const ids = auditItems.map((i) => i.id);
  runBatchGeneration(ids);
});
el("btnRetryFailed")?.addEventListener("click", () => {
  runBatchGeneration([...failedProductIds]);
});

loadImageAudit();
