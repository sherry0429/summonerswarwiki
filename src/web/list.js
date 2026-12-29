(() => {
  "use strict";

  const $ = (id) => document.getElementById(id);
  const authToken =
    document.querySelector('meta[name="sw-token"]')?.getAttribute("content") || "";
  const authHeaders = authToken ? { "X-Auth-Token": authToken } : {};

  const PLACEHOLDER = "static/placeholder.svg";
  const PAGE_SIZE = 10;
  const ELEMENT_COLORS = {
    water: "#54a8ff",
    fire: "#ff7357",
    wind: "#62d69a",
    light: "#f4cd6a",
    dark: "#b18cff",
  };
  const ELEMENT_LABELS = {
    water: "水",
    fire: "火",
    wind: "风",
    light: "光",
    dark: "暗",
  };
  const SORT_LABELS = {
    stars: "星级",
    hp: "体力",
    defense: "防御",
    speed: "速度",
    attack: "攻击",
    crit: "暴击",
    name: "名称",
  };
  const SORT_FIELDS = new Set(Object.keys(SORT_LABELS));
  const TAG_LABELS = {
    aoe_strip: "群体清除",
    aoe_immunity: "群体免疫",
    hp_damage: "体力输出手",
    atk_damage: "攻击输出手",
    breaker: "强拆输出手",
    defense_break: "破甲位",
    offturn_support: "回合外辅助",
    speed_lead: "抢先辅助",
    control: "控制辅助",
    oblivion: "忘却",
    interrupt: "打断辅助",
    healer: "恢复辅助",
    cleanse: "解除状态",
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

  const listMeta = $("list-meta");
  const listSummary = $("list-summary");
  const listTable = $("list-table");
  const listHead = $("list-head");
  const monsterRows = $("monster-rows");
  const listEmpty = $("list-empty");
  const listError = $("list-error");
  const pagination = $("pagination");
  const prevPage = $("prev-page");
  const nextPage = $("next-page");
  const jumpPage = $("jump-page");
  const pageInput = $("page-input");
  const pageTotal = $("page-total");
  const pageCount = $("page-count");
  const elementFilters = $("element-filters");
  const starFilters = $("star-filters");
  const nameFilter = $("name-filter");
  const tagFilter = $("tag-filter");
  const sortField = $("sort-field");
  const sortOrder = $("sort-order");

  const state = {
    page: 1,
    total: 0,
    totalPages: 1,
    sort: "stars",
    order: "desc",
    element: "",
    stars: "",
    tag: "",
    query: "",
    loading: false,
    error: false,
    requestId: 0,
  };

  // ------------------------------------------------------------------
  // Helpers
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

  const elementKey = (element) => String(element || "").toLowerCase();

  const elementStyle = (element) => {
    const color = ELEMENT_COLORS[elementKey(element)] || "#8b95aa";
    return `--el:${color}`;
  };

  const imageOf = (monster) =>
    (monster && monster.image && monster.image.url) ||
    (monster && monster.image_url) ||
    PLACEHOLDER;

  const starsText = (stars) => {
    const n = Number(stars);
    if (!n || n < 1) return "—";
    return "★".repeat(Math.min(n, 6));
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

  const searchBase = new URL("./", window.location.href);

  function searchHref(monsterId) {
    const url = new URL(searchBase.href);
    url.searchParams.set("q", String(monsterId));
    return url.href;
  }

  function defaultOrder(field) {
    return field === "name" ? "asc" : "desc";
  }

  function buildApiUrl() {
    const url = new URL("api/monsters", window.location.href);
    url.searchParams.set("limit", String(PAGE_SIZE));
    url.searchParams.set("offset", String((state.page - 1) * PAGE_SIZE));
    url.searchParams.set("sort", state.sort);
    url.searchParams.set("order", state.order);
    if (state.element) url.searchParams.set("element", state.element);
    if (state.stars) url.searchParams.set("stars", state.stars);
    if (state.tag) url.searchParams.set("tag", state.tag);
    if (state.query) url.searchParams.set("q", state.query);
    return url.toString();
  }

  function sortLabel(field) {
    return SORT_LABELS[field] || field;
  }

  // ------------------------------------------------------------------
  // Rendering
  // ------------------------------------------------------------------

  function tagBadges(monster) {
    const tags = Array.isArray(monster.tags) ? monster.tags : [];
    if (!tags.length) return '<span class="tag-empty">—</span>';
    return tags
      .map((tag) => {
        const color = TAG_COLORS[tag.key] || "#8b95aa";
        return `<span class="tag-badge" style="--tag:${color}">${escapeHtml(tag.label)}</span>`;
      })
      .join("");
  }

  function monsterRow(monster) {
    const element = elementKey(monster.element);
    const elementLabel = ELEMENT_LABELS[element] || monster.element || "—";
    const stars = Number(monster.natural_stars);
    const starText = starsText(stars);
    const name = monster.display_name || monster.name || `Monster #${monster.monster_id}`;
    const family = monster.family_name || "—";
    const crit = monster.crit_rate == null ? "—" : `${monster.crit_rate}%`;
    const href = searchHref(monster.monster_id);
    return `
      <a class="monster-row" href="${escapeHtml(href)}" style="${elementStyle(monster.element)}"
        aria-label="查看 ${escapeHtml(name)}，${escapeHtml(elementLabel)}属性，${stars >= 1 ? `${stars}星` : "星级未知"}">
        <span class="row-ident">
          <img src="${escapeHtml(imageOf(monster))}" alt="" loading="lazy">
          <span class="row-name-wrap">
            <span class="row-name">${escapeHtml(name)}</span>
            <span class="row-meta">#${escapeHtml(monster.monster_id)} · ${escapeHtml(family)}</span>
            <span class="row-tags">${tagBadges(monster)}</span>
          </span>
        </span>
        <span class="row-element"><span class="element-badge">${escapeHtml(elementLabel)}</span></span>
        <span class="row-stars" title="${stars >= 1 ? `${stars}星` : "星级未知"}">${escapeHtml(starText)}</span>
        <span class="row-stat"><span class="stat-label">体力</span><span class="stat-value">${fmtInt(monster.base_hp)}</span></span>
        <span class="row-stat"><span class="stat-label">防御</span><span class="stat-value">${fmtInt(monster.base_defense)}</span></span>
        <span class="row-stat"><span class="stat-label">速度</span><span class="stat-value">${fmtInt(monster.base_speed)}</span></span>
        <span class="row-stat"><span class="stat-label">攻击</span><span class="stat-value">${fmtInt(monster.base_attack)}</span></span>
        <span class="row-stat"><span class="stat-label">暴击</span><span class="stat-value">${escapeHtml(crit)}</span></span>
        <span class="row-action">查看详情</span>
      </a>`;
  }

  function updateSortControls() {
    sortField.value = state.sort;
    sortOrder.textContent = state.order === "desc" ? "降序" : "升序";
    sortOrder.setAttribute(
      "aria-label",
      state.order === "desc" ? "当前降序，点击切换为升序" : "当前升序，点击切换为降序"
    );
    listHead.querySelectorAll(".sort-button").forEach((button) => {
      const active = button.dataset.sort === state.sort;
      button.classList.toggle("active", active);
      const arrow = button.querySelector(".sort-arrow");
      if (arrow) arrow.textContent = active ? (state.order === "desc" ? "▼" : "▲") : "";
      button.setAttribute("aria-pressed", active ? "true" : "false");
    });
  }

  function updateSummary(index) {
    if (index && index.monsters != null) {
      listMeta.textContent = `共 ${fmtInt(index.monsters)} 魔灵`;
    }
    const bits = [`共 ${fmtInt(state.total)} 条`, `第 ${state.page} / ${state.totalPages} 页`];
    if (state.element) bits.push(`属性：${ELEMENT_LABELS[state.element] || state.element}`);
    if (state.stars) bits.push(`星级：${state.stars}星`);
    if (state.tag) bits.push(`标签：${TAG_LABELS[state.tag] || state.tag}`);
    if (state.query) bits.push(`名称/标签含「${state.query}」`);
    bits.push(`排序：${sortLabel(state.sort)} ${state.order === "desc" ? "降序" : "升序"}`);
    listSummary.textContent = bits.join(" · ");
  }

  function updatePagination() {
    const totalPages = Math.max(1, Math.ceil(state.total / PAGE_SIZE));
    state.totalPages = totalPages;
    pageTotal.textContent = fmtInt(totalPages);
    pageInput.max = String(totalPages);
    pageInput.value = String(state.page);
    pageCount.textContent = `共 ${fmtInt(state.total)} 条`;
    prevPage.disabled = state.loading || state.page <= 1;
    nextPage.disabled = state.loading || state.page >= totalPages;
    jumpPage.disabled = state.loading;
    pageInput.disabled = state.loading;
    pagination.classList.toggle("hidden", state.error || state.total === 0);
  }

  function setLoading(loading) {
    state.loading = loading;
    listTable.setAttribute("aria-busy", loading ? "true" : "false");
    prevPage.disabled = loading || state.page <= 1;
    nextPage.disabled = loading || state.page >= state.totalPages;
    jumpPage.disabled = loading;
    pageInput.disabled = loading;
  }

  function showError(message) {
    state.error = true;
    listError.textContent = message;
    listError.classList.remove("hidden");
    listEmpty.classList.add("hidden");
    listTable.classList.add("hidden");
    pagination.classList.add("hidden");
    listSummary.textContent = "加载失败";
  }

  function clearError() {
    state.error = false;
    listError.classList.add("hidden");
    listError.textContent = "";
  }

  function renderRows(records) {
    clearError();
    if (!records.length) {
      monsterRows.innerHTML = "";
      listEmpty.classList.remove("hidden");
      listTable.classList.add("hidden");
      pagination.classList.add("hidden");
      return;
    }
    listEmpty.classList.add("hidden");
    listTable.classList.remove("hidden");
    pagination.classList.remove("hidden");
    monsterRows.innerHTML = records.map(monsterRow).join("");
    monsterRows.querySelectorAll("img").forEach(bindImageFallback);
  }

  // ------------------------------------------------------------------
  // Loading
  // ------------------------------------------------------------------

  async function loadPage() {
    const token = ++state.requestId;
    setLoading(true);
    clearError();
    listEmpty.classList.add("hidden");
    listTable.classList.remove("hidden");
    monsterRows.innerHTML = `<div class="list-loading"><span class="list-spinner" aria-hidden="true"></span> 正在读取魔灵数据…</div>`;
    listSummary.textContent = "正在加载魔灵列表…";

    try {
      const response = await fetch(buildApiUrl(), {
        headers: { Accept: "application/json", ...authHeaders },
      });
      const data = await response.json();
      if (token !== state.requestId) return;
      if (!response.ok || !Array.isArray(data.monsters)) {
        throw new Error(data.error || `列表加载失败 (${response.status})`);
      }

      state.total = Number(data.total) || 0;
      state.totalPages = Math.max(1, Math.ceil(state.total / PAGE_SIZE));
      if (state.page > state.totalPages) {
        state.page = state.totalPages;
        loadPage();
        return;
      }

      renderRows(data.monsters);
      updateSummary(data.index);
      updatePagination();
      updateSortControls();
    } catch (error) {
      if (token !== state.requestId) return;
      showError(`无法加载魔灵列表：${error.message || error}`);
    } finally {
      if (token === state.requestId) {
        setLoading(false);
        updatePagination();
      }
    }
  }

  // ------------------------------------------------------------------
  // Filters / sorting / pagination
  // ------------------------------------------------------------------

  function setElement(value) {
    state.element = value;
    elementFilters.querySelectorAll(".chip").forEach((chip) => {
      chip.classList.toggle("active", chip.dataset.value === value);
    });
    state.page = 1;
    loadPage();
  }

  function setStars(value) {
    state.stars = value;
    starFilters.querySelectorAll(".chip").forEach((chip) => {
      chip.classList.toggle("active", chip.dataset.value === value);
    });
    state.page = 1;
    loadPage();
  }

  function setSort(field, order) {
    if (!SORT_FIELDS.has(field)) return;
    state.sort = field;
    state.order = order === "asc" ? "asc" : "desc";
    state.page = 1;
    updateSortControls();
    loadPage();
  }

  elementFilters.addEventListener("click", (event) => {
    const chip = event.target.closest(".chip");
    if (chip) setElement(chip.dataset.value || "");
  });

  starFilters.addEventListener("click", (event) => {
    const chip = event.target.closest(".chip");
    if (chip) setStars(chip.dataset.value || "");
  });

  function setTag(value) {
    state.tag = TAG_LABELS[value] ? value : "";
    state.page = 1;
    loadPage();
  }

  tagFilter.addEventListener("change", () => setTag(tagFilter.value));

  let nameTimer = null;
  nameFilter.addEventListener("input", () => {
    window.clearTimeout(nameTimer);
    nameTimer = window.setTimeout(() => {
      state.query = nameFilter.value.trim();
      state.page = 1;
      loadPage();
    }, 250);
  });

  sortField.addEventListener("change", () => {
    const field = sortField.value;
    setSort(field, defaultOrder(field));
  });

  sortOrder.addEventListener("click", () => {
    setSort(state.sort, state.order === "desc" ? "asc" : "desc");
  });

  listHead.addEventListener("click", (event) => {
    const button = event.target.closest(".sort-button");
    if (!button) return;
    const field = button.dataset.sort;
    if (field === state.sort) {
      setSort(field, state.order === "desc" ? "asc" : "desc");
    } else {
      setSort(field, defaultOrder(field));
    }
  });

  function goToPage(value) {
    const requested = Number.parseInt(String(value), 10);
    const target = Math.max(
      1,
      Math.min(state.totalPages, Number.isFinite(requested) ? requested : 1)
    );
    if (target === state.page) {
      pageInput.value = String(target);
      return;
    }
    state.page = target;
    loadPage();
  }

  prevPage.addEventListener("click", () => {
    if (state.page > 1) {
      state.page -= 1;
      loadPage();
    }
  });

  nextPage.addEventListener("click", () => {
    if (state.page < state.totalPages) {
      state.page += 1;
      loadPage();
    }
  });

  jumpPage.addEventListener("click", () => goToPage(pageInput.value));

  pageInput.addEventListener("keydown", (event) => {
    if (event.key === "Enter") {
      event.preventDefault();
      goToPage(pageInput.value);
    }
  });

  pageInput.addEventListener("change", () => goToPage(pageInput.value));

  // ------------------------------------------------------------------
  // Initial state (supports shareable links)
  // ------------------------------------------------------------------

  const params = new URLSearchParams(window.location.search);
  const initialSort = params.get("sort");
  const initialOrder = params.get("order");
  const initialElement = params.get("element");
  const initialStars = params.get("stars");
  const initialTag = params.get("tag") || params.get("tags");
  const initialQuery = params.get("q") || params.get("name");
  const initialPage = Number.parseInt(params.get("page") || "1", 10);

  if (SORT_FIELDS.has(initialSort || "")) state.sort = initialSort;
  if (initialOrder === "asc" || initialOrder === "desc") state.order = initialOrder;
  if (initialElement) state.element = initialElement;
  if (initialStars) state.stars = initialStars;
  if (initialTag) {
    const firstTag = initialTag.split(",")[0].trim();
    state.tag = TAG_LABELS[firstTag] ? firstTag : "";
    tagFilter.value = state.tag;
  }
  if (initialQuery) {
    state.query = initialQuery.trim();
    nameFilter.value = initialQuery;
  }
  if (Number.isFinite(initialPage) && initialPage > 0) state.page = initialPage;

  elementFilters.querySelectorAll(".chip").forEach((chip) => {
    chip.classList.toggle("active", chip.dataset.value === state.element);
  });
  starFilters.querySelectorAll(".chip").forEach((chip) => {
    chip.classList.toggle("active", chip.dataset.value === state.stars);
  });
  updateSortControls();
  loadPage();
})();
