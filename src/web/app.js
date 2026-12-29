(() => {
  "use strict";

  const $ = (id) => document.getElementById(id);
  const form = $("search-form");
  const queryInput = $("query");
  const searchButton = $("search-button");
  const uploadButton = $("upload-button");
  const fileInput = $("file-input");
  const uploadPreview = $("upload-preview");
  const uploadThumb = $("upload-thumb");
  const uploadName = $("upload-name");
  const clearUpload = $("clear-upload");
  const message = $("message");
  const results = $("results");
  const indexMeta = $("index-meta");

  const authToken =
    document.querySelector('meta[name="sw-token"]')?.getAttribute("content") || "";
  const authHeaders = authToken ? { "X-Auth-Token": authToken } : {};

  const PLACEHOLDER = "static/placeholder.svg";
  const ELEMENT_COLORS = {
    water: "#54a8ff",
    fire: "#ff7357",
    wind: "#62d69a",
    light: "#f4cd6a",
    dark: "#b18cff",
  };
  const TAG_COLORS = {
    aoe_strip: "#ff9f6a",
    aoe_immunity: "#6fb7ff",
    hp_damage: "#78d6a2",
    atk_damage: "#ff7b7b",
    breaker: "#c08cff",
    defense_break: "#e0a35c",
    offturn_support: "#67d6d6",
    speed_lead: "#e7c96a",
    control: "#f28fb3",
    oblivion: "#d8b4fe",
    interrupt: "#a88cff",
    healer: "#6fd6a8",
    cleanse: "#8ad6e8",
  };

  const state = {
    loading: false,
    pendingImage: null,
    monsters: [],
    candidates: [],
    selectedId: null,
    lastResponse: null,
  };

  // ------------------------------------------------------------------
  // Formatting helpers
  // ------------------------------------------------------------------

  const escapeHtml = (value) =>
    String(value == null ? "" : value)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");

  const fmtInt = (value) => {
    if (value == null || Number.isNaN(Number(value))) return "—";
    return Number(value).toLocaleString("en-US");
  };

  const fmtPct = (value, digits = 1) => {
    if (value == null || Number.isNaN(Number(value))) return "—";
    return `${Number(value).toFixed(digits)}%`;
  };

  const fmtRate = (value, digits = 1) => {
    if (value == null || Number.isNaN(Number(value))) return "—";
    return `${(Number(value) * 100).toFixed(digits)}%`;
  };

  const elementKey = (element) => String(element || "").toLowerCase();

  const elementStyle = (element) => {
    const color = ELEMENT_COLORS[elementKey(element)] || "#8b95aa";
    return `--el:${color}`;
  };

  const imageOf = (monster) =>
    (monster && monster.image && monster.image.url) ||
    (monster && monster.image_url) ||
    PLACEHOLDER;

  const starsOf = (monster) => {
    const n = Number(monster && monster.natural_stars);
    if (!n || n < 1) return "—";
    return `${"★".repeat(Math.min(n, 6))}${n > 6 ? ` ${n}` : ""}`;
  };

  const leaderSkill = (monster) => {
    const attr = monster && monster.leader_skill_attribute;
    const amount = monster && monster.leader_skill_amount;
    const area = monster && monster.leader_skill_area;
    if (!attr) return "—";
    const bits = [escapeHtml(attr)];
    if (amount != null) bits.push(`+${escapeHtml(amount)}%`);
    if (area) bits.push(`<span class="muted">${escapeHtml(area)}</span>`);
    return bits.join(" ");
  };

  const bindImageFallback = (img) => {
    img.addEventListener(
      "error",
      () => {
        if (img.dataset.fallback) return;
        img.dataset.fallback = "1";
        img.src = PLACEHOLDER;
      },
      { once: true }
    );
  };

  // ------------------------------------------------------------------
  // UI state helpers
  // ------------------------------------------------------------------

  function setLoading(value) {
    state.loading = value;
    searchButton.disabled = value;
    searchButton.classList.toggle("loading", value);
    searchButton.querySelector(".button-label").textContent = value ? "匹配中" : "搜索";
  }

  function showMessage(text, info = false) {
    message.textContent = text;
    message.classList.toggle("info", info);
    message.classList.remove("hidden");
  }

  function hideMessage() {
    message.classList.add("hidden");
    message.textContent = "";
  }

  function hideResults() {
    results.classList.add("hidden");
    results.innerHTML = "";
  }

  function resetUpload() {
    state.pendingImage = null;
    uploadPreview.classList.add("hidden");
    uploadThumb.removeAttribute("src");
    uploadName.textContent = "待匹配图片";
  }

  function showUpload(dataUrl, name) {
    state.pendingImage = dataUrl;
    uploadThumb.src = dataUrl;
    uploadName.textContent = name || "待匹配图片";
    uploadPreview.classList.remove("hidden");
  }

  function updateIndexMeta(index) {
    if (!index) return;
    indexMeta.textContent = `${fmtInt(index.monsters)} 魔灵 · ${fmtInt(index.icons)} 图标`;
  }

  // ------------------------------------------------------------------
  // Searching
  // ------------------------------------------------------------------

  function looksLikeBase64Image(text) {
    const t = text.trim();
    if (/^data:image\//i.test(t)) return true;
    return t.length > 400 && /^[A-Za-z0-9+/=\s_-]+$/.test(t);
  }

  async function runSearch() {
    if (state.loading) return;

    const raw = queryInput.value.trim();
    let payload;
    let queryType;

    if (state.pendingImage) {
      payload = { image_base64: state.pendingImage, embed_images: "none" };
      queryType = "image";
    } else if (!raw) {
      hideResults();
      hideMessage();
      return;
    } else if (looksLikeBase64Image(raw)) {
      payload = { image_base64: raw, embed_images: "none" };
      queryType = "image";
    } else if (/^#?\d+$/.test(raw)) {
      payload = { monster_id: raw.replace(/^#/, ""), embed_images: "none" };
      queryType = "id";
    } else {
      payload = { name: raw, embed_images: "none" };
      queryType = "name";
    }

    setLoading(true);
    hideMessage();

    try {
      const response = await fetch("api/search", {
        method: "POST",
        headers: { "Content-Type": "application/json", ...authHeaders },
        body: JSON.stringify(payload),
      });
      let data;
      try {
        data = await response.json();
      } catch {
        throw new Error(`服务器返回了非 JSON 响应 (${response.status})`);
      }
      if (!response.ok) {
        showMessage(data.error || `搜索失败 (${response.status})`);
        hideResults();
        return;
      }

      state.monsters = Array.isArray(data.monsters) ? data.monsters : [];
      state.candidates = Array.isArray(data.candidates) ? data.candidates : [];
      state.selectedId = state.monsters.length ? state.monsters[0].monster_id : null;
      state.lastResponse = { ...data, queryType };
      updateIndexMeta(data.index);
      renderResults(state.lastResponse);
    } catch (error) {
      showMessage(`无法完成搜索：${error.message || error}`);
      hideResults();
    } finally {
      setLoading(false);
    }
  }

  async function fetchMonster(monsterId, nightmareLimit = 3) {
    try {
      const response = await fetch(
        `api/search?monster_id=${encodeURIComponent(monsterId)}&embed_images=none&nightmare_limit=${encodeURIComponent(nightmareLimit)}`,
        { headers: authHeaders }
      );
      const data = await response.json();
      if (!response.ok || !data.monsters || !data.monsters.length) return null;
      const monster = data.monsters[0];
      const existing = state.monsters.findIndex((m) => m.monster_id === monster.monster_id);
      if (existing >= 0) state.monsters[existing] = monster;
      else state.monsters.push(monster);
      return monster;
    } catch {
      return null;
    }
  }

  async function selectMonster(monsterId) {
    let monster = state.monsters.find((m) => m.monster_id === monsterId);
    if (!monster) {
      monster = await fetchMonster(monsterId);
      if (!monster) return;
    }
    state.selectedId = monsterId;
    if (state.lastResponse) renderResults(state.lastResponse);
  }

  // ------------------------------------------------------------------
  // Rendering
  // ------------------------------------------------------------------

  function resultHeading(data) {
    const type = data.queryType || data.match_type;
    const monsters = state.monsters;
    const primary = monsters.find((m) => m.monster_id === state.selectedId) || monsters[0];

    if (!monsters.length) {
      const q = data.query && data.query.value ? `「${data.query.value}」` : "该条件";
      return {
        eyebrow: "NO MATCH",
        title: "未找到匹配的魔灵",
        sub: `${escapeHtml(q)} 没有对应结果${
          data.suggestions && data.suggestions.length ? "，以下为相近名称" : ""
        }`,
        note: "",
      };
    }

    if (type === "image") {
      const confidence =
        data.confidence != null ? `相似度 ${Number(data.confidence).toFixed(1)}%` : "";
      const margin =
        data.margin != null ? `领先 ${Math.max(0, Number(data.margin) * 100).toFixed(1)} 分` : "";
      const subBits = [confidence, margin].filter(Boolean);
      return {
        eyebrow: "IMAGE MATCH",
        title: `${escapeHtml(primary.display_name || primary.name || "未知魔灵")}`,
        sub: `${subBits.join(" · ")}${subBits.length ? " · " : ""}共 ${fmtInt(
          state.candidates.length
        )} 个候选`,
        note: (data.notes || []).map(escapeHtml).join("<br>"),
      };
    }

    if (type === "id") {
      return {
        eyebrow: "ID LOOKUP",
        title: escapeHtml(primary.display_name || primary.name || "未知魔灵"),
        sub: `monster_id=${escapeHtml(primary.monster_id)}`,
        note: "",
      };
    }

    return {
      eyebrow: "NAME LOOKUP",
      title: `找到 ${fmtInt(monsters.length)} 个魔灵`,
      sub: data.query && data.query.value ? `名称「${escapeHtml(data.query.value)}」` : "",
      note: "",
    };
  }

  function renderResults(data) {
    const heading = resultHeading(data);
    results.innerHTML = "";
    results.classList.remove("hidden");

    const head = document.createElement("div");
    head.className = "result-head";
    head.innerHTML = `
      <div>
        <p class="result-eyebrow">${heading.eyebrow}</p>
        <h2 class="result-title">${heading.title}</h2>
        <p class="result-sub">${heading.sub}</p>
        ${heading.note ? `<p class="result-note">${heading.note}</p>` : ""}
      </div>
    `;
    results.appendChild(head);

    const candidatePool =
      state.candidates.length > 0
        ? state.candidates
        : (data.suggestions || []).map((s) => ({ ...s, suggestion: true }));

    if (candidatePool.length > 1 || (candidatePool.length === 1 && data.queryType === "image")) {
      const row = document.createElement("div");
      row.className = "candidates";
      row.setAttribute("role", "listbox");
      candidatePool.forEach((candidate) => {
        if (!candidate.monster_id) return;
        const button = document.createElement("button");
        button.type = "button";
        button.className = "candidate";
        button.dataset.id = candidate.monster_id;
        button.setAttribute("role", "option");
        if (candidate.monster_id === state.selectedId) {
          button.classList.add("active");
          button.setAttribute("aria-selected", "true");
        }

        const img = document.createElement("img");
        img.alt = "";
        img.loading = "lazy";
        img.src = candidate.image_url || PLACEHOLDER;
        bindImageFallback(img);

        const copy = document.createElement("span");
        copy.className = "candidate-copy";
        const strong = document.createElement("strong");
        strong.textContent = candidate.display_name || candidate.name || `#${candidate.monster_id}`;
        const small = document.createElement("small");
        const bits = [candidate.element || "—"];
        if (candidate.pick_rate != null) bits.push(`Pick ${fmtPct(candidate.pick_rate, 2)}`);
        if (candidate.suggestion) bits.push("相近名称");
        small.textContent = bits.join(" · ");
        if (candidate.same_icon) {
          const badge = document.createElement("span");
          badge.className = "same-icon";
          badge.textContent = "同图标";
          strong.appendChild(badge);
        }
        copy.append(strong, small);

        button.append(img, copy);

        if (candidate.colour_score != null) {
          const score = document.createElement("span");
          score.className = "candidate-score";
          score.textContent = `${(Number(candidate.colour_score) * 100).toFixed(1)}%`;
          button.appendChild(score);
        }
        row.appendChild(button);
      });
      results.appendChild(row);
    }

    const monster = state.monsters.find((m) => m.monster_id === state.selectedId) || state.monsters[0];
    if (monster) {
      results.appendChild(buildMonsterCard(monster));
    } else {
      results.appendChild(buildEmptyCard(data));
    }
  }

  function buildEmptyCard(data) {
    const empty = document.createElement("div");
    empty.className = "monster-card";
    empty.innerHTML = `
      <div class="empty-nightmare" style="padding:48px 24px">
        <p style="font-size:14px;margin:0 0 8px">没有匹配到魔灵</p>
        <p style="margin:0;font-size:12px">
          ${escapeHtml(
            (data.notes && data.notes.length && data.notes.join("；")) ||
              "请检查名称/ID，或换一张更清晰的图标图片。"
          )}
        </p>
      </div>
    `;
    return empty;
  }

  function tagBadges(monster) {
    const tags = Array.isArray(monster.tags) ? monster.tags : [];
    if (!tags.length) return "—";
    return tags
      .map((tag) => {
        const color = TAG_COLORS[tag.key] || "#8b95aa";
        return `<span class="tag-badge" style="--tag:${color}">${escapeHtml(tag.label)}</span>`;
      })
      .join(" ");
  }

  function buildMonsterCard(monster) {
    const card = document.createElement("article");
    card.className = "monster-card";

    const stats = [
      { label: "Pick Rate", value: monster.pick_rate, suffix: "%", bar: monster.pick_rate },
      { label: "Win Rate", value: monster.win_rate, suffix: "%", bar: monster.win_rate },
      { label: "Ban Rate", value: monster.ban_rate, suffix: "%", bar: monster.ban_rate },
      { label: "Lead Rate", value: monster.lead_rate, suffix: "%", bar: monster.lead_rate },
    ];

    const statsHtml = stats
      .map((stat) => {
        const display =
          stat.value == null ? "—" : `${Number(stat.value).toFixed(2)}`;
        const width =
          stat.bar == null ? 0 : Math.max(0, Math.min(100, Number(stat.bar)));
        return `
          <div class="stat">
            <div class="stat-label">${stat.label}</div>
            <div class="stat-value">${display}<small>${stat.value == null ? "" : stat.suffix}</small></div>
            <div class="stat-bar"><span style="width:${width}%"></span></div>
          </div>`;
      })
      .join("");

    const rune = (monster.monster_community_summary || [])[0];
    const runeSet = rune && rune.top_rune_set;
    const builds = rune && rune.total_builds_analyzed;

    const attributeItems = [
      ["元素", escapeHtml(monster.element || "—")],
      ["家族", escapeHtml(monster.family_name || "—")],
      ["基础体力", fmtInt(monster.base_hp)],
      ["基础防御", fmtInt(monster.base_defense)],
      ["基础速度", monster.base_speed != null ? `${escapeHtml(monster.base_speed)}` : "—"],
      ["基础攻击", fmtInt(monster.base_attack)],
      ["基础暴击", monster.crit_rate != null ? `${escapeHtml(monster.crit_rate)}%` : "—"],
      ["自然星级", starsOf(monster)],
      ["标签", tagBadges(monster)],
      ["队长技能", leaderSkill(monster)],
      ["图标文件", monster.image && monster.image.filename ? escapeHtml(monster.image.filename) : "—"],
    ];

    const attributesHtml = attributeItems
      .map(
        ([label, value]) => `
        <div class="attr">
          <div class="attr-label">${label}</div>
          <div class="attr-value">${value}</div>
        </div>`
      )
      .join("");

    const counts = [
      ["Pick", monster.pick_count],
      ["Win", monster.win_count],
      ["Ban", monster.ban_count],
      ["Lead", monster.lead_count],
    ]
      .map(
        ([label, value]) => `
        <div class="count">
          <div class="count-label">${label}</div>
          <div class="count-value">${fmtInt(value)}</div>
        </div>`
      )
      .join("");

    const picks = Array.isArray(monster.nightmare_picks) ? monster.nightmare_picks : [];
    const nightmareTotal = Number(monster.nightmare_total || picks.length);
    const nightmareReturned = Number(monster.nightmare_returned || picks.length);
    const nightmareHtml = picks.length
      ? `
        <div class="nightmare-wrap">
          <div class="nightmare-scroll">
            <table class="nightmare-table">
              <thead>
                <tr>
                  <th style="width:34px">#</th>
                  <th>对手组合</th>
                  <th class="num">胜率</th>
                  <th class="num">胜 / 选</th>
                </tr>
              </thead>
              <tbody>
                ${picks
                  .map((pick) => {
                    const winRate = pick.win_rate == null ? null : Number(pick.win_rate) * 100;
                    const winClass = winRate != null && winRate >= 50 ? "win" : "loss";
                    return `
                      <tr>
                        <td class="rank">${escapeHtml(pick.rank)}</td>
                        <td>
                          <div class="duo">
                            ${opponentButton(pick.opponent1)}
                            <span class="vs">VS</span>
                            ${opponentButton(pick.opponent2)}
                          </div>
                        </td>
                        <td class="num ${winClass}">${winRate == null ? "—" : `${winRate.toFixed(1)}%`}</td>
                        <td class="num">${fmtInt(pick.win_total)} / ${fmtInt(pick.pick_total)}</td>
                      </tr>`;
                  })
                  .join("")}
              </tbody>
            </table>
          </div>
        </div>`
      : `<div class="nightmare-wrap"><div class="empty-nightmare">暂无噩梦对局数据</div></div>`;

    card.innerHTML = `
      <div class="monster-hero">
        <div class="portrait" style="${elementStyle(monster.element)}">
          <img src="${escapeHtml(imageOf(monster))}" alt="${escapeHtml(
      monster.display_name || monster.name || "魔灵"
    )}" loading="eager">
        </div>
        <div class="identity">
          <span class="element-badge">${escapeHtml(monster.element || "Unknown")}</span>
          <h2>${escapeHtml(monster.display_name || monster.name || "未知魔灵")}</h2>
          <p class="family">${escapeHtml(monster.family_name || "—")} · ${starsOf(monster)}</p>
          <div class="id-row">
            <span class="pill"><strong>ID</strong> ${escapeHtml(monster.monster_id)}</span>
            ${
              monster.has_stats
                ? `<span class="pill"><strong>Pick</strong> ${fmtPct(monster.pick_rate, 2)}</span>`
                : `<span class="pill">暂无 Pick 数据</span>`
            }
            ${
              monster.image_available
                ? ""
                : `<span class="pill" style="color:var(--gold)">暂无图标 · 不参与图像匹配</span>`
            }
          </div>
        </div>
        <div class="stat-rail">${statsHtml}</div>
      </div>
      <div class="card-body">
        <div>
          <div class="section-title">属性 <small>ATTRIBUTES</small></div>
          <div class="attr-grid">${attributesHtml}</div>
          <div class="section-title">样本量 <small>COUNTS</small></div>
          <div class="counts">${counts}</div>
          ${
            runeSet
              ? `<div class="rune-note">常见符文：${escapeHtml(runeSet)}${
                  builds ? ` · ${fmtInt(builds)} 次构筑分析` : ""
                }</div>`
              : ""
          }
        </div>
        <div>
          <div class="nightmare-head">
            <div class="section-title" style="margin-top:24px">噩梦对局 <small>NIGHTMARE PICKS</small></div>
            <span class="pill">${fmtInt(nightmareReturned)} / ${fmtInt(nightmareTotal)} 组</span>
          </div>
          ${nightmareTotal > nightmareReturned
            ? `<button class="ghost-button load-all-nightmare" type="button" data-id="${escapeHtml(
                monster.monster_id
              )}">显示全部 ${fmtInt(nightmareTotal)} 组</button>`
            : ""}
          ${nightmareHtml}
        </div>
      </div>
    `;

    card.querySelectorAll("img").forEach(bindImageFallback);
    return card;
  }

  function opponentButton(opponent) {
    if (!opponent) return `<span class="opponent"><span>—</span></span>`;
    const name = opponent.display_name || opponent.name || `#${opponent.monster_id}`;
    return `
      <button class="opponent" type="button" data-id="${escapeHtml(opponent.monster_id)}" title="查看 ${escapeHtml(name)}">
        <img src="${escapeHtml(imageOf(opponent))}" alt="" loading="lazy">
        <span>${escapeHtml(name)}</span>
      </button>`;
  }

  // ------------------------------------------------------------------
  // Events
  // ------------------------------------------------------------------

  form.addEventListener("submit", (event) => {
    event.preventDefault();
    runSearch();
  });

  queryInput.addEventListener("input", () => {
    if (state.pendingImage) resetUpload();
  });

  uploadButton.addEventListener("click", () => fileInput.click());
  fileInput.addEventListener("change", () => {
    const file = fileInput.files && fileInput.files[0];
    fileInput.value = "";
    if (file) handleImageFile(file);
  });

  clearUpload.addEventListener("click", () => {
    resetUpload();
    queryInput.focus();
    hideResults();
    hideMessage();
  });

  function handleImageFile(file) {
    if (!file.type || !file.type.startsWith("image/")) {
      showMessage("请选择图片文件（PNG / JPEG / WebP）");
      return;
    }
    if (file.size > 25 * 1024 * 1024) {
      showMessage("图片过大，请选择 25 MB 以内的图片");
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      showUpload(reader.result, file.name);
      queryInput.value = "";
      runSearch();
    };
    reader.onerror = () => showMessage("读取图片失败，请重试");
    reader.readAsDataURL(file);
  }

  document.addEventListener("paste", (event) => {
    const items = Array.from((event.clipboardData && event.clipboardData.items) || []);
    const imageItem = items.find((item) => item.type && item.type.startsWith("image/"));
    if (!imageItem) return;
    const file = imageItem.getAsFile();
    if (file) {
      event.preventDefault();
      handleImageFile(file);
    }
  });

  const dropZone = form;
  ["dragenter", "dragover"].forEach((name) => {
    dropZone.addEventListener(name, (event) => {
      event.preventDefault();
      form.classList.add("dragging");
    });
  });
  ["dragleave", "drop"].forEach((name) => {
    dropZone.addEventListener(name, (event) => {
      event.preventDefault();
      form.classList.remove("dragging");
    });
  });
  dropZone.addEventListener("drop", (event) => {
    const file = event.dataTransfer && event.dataTransfer.files && event.dataTransfer.files[0];
    if (file) handleImageFile(file);
  });

  results.addEventListener("click", async (event) => {
    const candidate = event.target.closest(".candidate");
    if (candidate) {
      const id = Number(candidate.dataset.id);
      if (id) selectMonster(id);
      return;
    }
    const loadAll = event.target.closest(".load-all-nightmare");
    if (loadAll) {
      const id = Number(loadAll.dataset.id);
      if (id) {
        const monster = await fetchMonster(id, 0);
        if (monster) {
          state.selectedId = id;
          renderResults(state.lastResponse);
        }
      }
      return;
    }
    const opponent = event.target.closest(".opponent");
    if (opponent) {
      const id = Number(opponent.dataset.id);
      if (id) {
        resetUpload();
        queryInput.value = String(id);
        queryInput.focus();
        runSearch();
      }
    }
  });

  // Keyboard shortcut: "/" focuses the search box.
  document.addEventListener("keydown", (event) => {
    if (event.key === "/" && document.activeElement !== queryInput) {
      event.preventDefault();
      queryInput.focus();
    }
  });

  // Deep link: /?q=20505, /?name=Bastet, or /?q=<base64>.  This is still an
  // explicit search, so the empty-before-search rule is preserved.
  const initial = new URLSearchParams(window.location.search);
  const initialQuery =
    initial.get("q") || initial.get("name") || initial.get("monster_id") || initial.get("id");
  if (initialQuery) {
    queryInput.value = initialQuery;
    runSearch();
  }
})();
