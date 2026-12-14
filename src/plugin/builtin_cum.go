package plugin

import (
	"encoding/json"
	"strings"
)

// DefaultCumCreatorURL is the pre-configured cum.st creator subscription requested for out-of-the-box testing & browsing.
const (
	BuiltinCumPluginID   = "cum-st"
	DefaultCumCreatorURL = "https://cum.st/creators/patreon/6255090"
)

// BuiltinCumPackage returns the pre-configured AcayFlower afp1 plugin for cum.st
// with default creator subscription https://cum.st/creators/patreon/6255090.
func BuiltinCumPackage() *AFPPackage {
	return &AFPPackage{
		Protocol: ProtocolAFP1,
		Manifest: AFPManifest{
			Protocol:     ProtocolAFP1,
			ID:           BuiltinCumPluginID,
			Name:         "cum.st 创作者订阅",
			Version:      "1.0.0",
			Type:         "feed",
			Author:       "AcayFlower",
			Description:  "预置订阅 patreon/6255090（支持多尺寸图集与视频原画，也可输入任意 cum.st 创作者地址）",
			Adult:        false,
			Language:     []string{"zh", "en"},
			Capabilities: []string{"home", "category", "search", "detail"},
			Entry:        "main.js",
			OriginFormat: ProtocolAFP1,
			Inputs: []InputSpec{
				{
					Name:    "creator_url",
					Type:    "text",
					Label:   "创作者链接或平台/ID",
					Default: DefaultCumCreatorURL,
					Help:    "支持 https://cum.st/creators/patreon/6255090 或 patreon/6255090",
				},
				{
					Name:  "keyword",
					Type:  "text",
					Label: "关键词筛选（可选）",
					Help:  "只加载标题或简介包含该关键词的帖子",
				},
			},
		},
		Code: builtinCumPluginCode,
	}
}

// EnsureBuiltins installs pre-configured built-in plugins (such as cum.st) if not yet present in the manager.
func (m *Manager) EnsureBuiltins() error {
	if _, exists := m.Get(BuiltinCumPluginID); exists {
		return nil
	}
	pkg := BuiltinCumPackage()
	raw, err := json.Marshal(pkg)
	if err != nil {
		return err
	}
	_, err = m.installSingle(BuiltinCumPluginID+".afplugin", raw, "builtin://cum-st", "AcayFlower", "https://cum.st")
	return err
}

// DefaultCumCreatorTitle returns a friendly label for the pre-configured cum.st subscription.
func DefaultCumCreatorTitle(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == DefaultCumCreatorURL {
		return "cum.st · Patreon 6255090"
	}
	return "cum.st · " + raw
}

const builtinCumPluginCode = `
const DEFAULT_CREATOR = "https://cum.st/creators/patreon/6255090";
const SITE = "https://cum.st";
const CDN = "https://cdn.cum.st";
const IMG = "https://img.cum.st";
const HEADERS = {
  "Referer": "https://cum.st/",
  "Accept": "application/json, text/html;q=0.9, */*;q=0.8"
};

let activeService = "patreon";
let activeCreator = "6255090";
const postCache = Object.create(null);

function parseCreatorTarget(input) {
  const raw = String(input || "").trim();
  if (!raw) return null;
  let m = raw.match(/cum\.st\/(?:creators\/)?([a-z0-9_-]+)\/(?:user\/)?([^/?#]+)/i);
  if (m) return { service: m[1].toLowerCase(), creator: m[2] };
  m = raw.match(/^([a-z0-9_-]+)\/([a-z0-9._-]+)$/i);
  if (m) return { service: m[1].toLowerCase(), creator: m[2] };
  return null;
}

function pickVariant(att) {
  const variants = Array.isArray(att && att.variants) ? att.variants : [];
  if (variants.length === 0) return "";
  for (let i = 0; i < variants.length; i++) {
    const n = String(variants[i] && variants[i].name || "");
    if (/^original\./i.test(n)) return n;
  }
  for (let i = 0; i < variants.length; i++) {
    const n = String(variants[i] && variants[i].name || "");
    if (/\.(mp4|webm|m4v|mov|png|jpe?g|webp|gif)$/i.test(n)) return n;
  }
  return String(variants[0] && variants[0].name || "");
}

function inferKind(att, variantName) {
  const k = String(att && att.kind || "").toLowerCase();
  const mime = String(att && att.mimeType || "").toLowerCase();
  if (k === "video" || mime.indexOf("video/") === 0 || /\.(mp4|webm|m4v|mov|m3u8)$/i.test(variantName)) {
    return "video";
  }
  return "image";
}

function buildPostMedia(post) {
  const media = [];
  const seen = Object.create(null);
  const atts = Array.isArray(post && post.attachments) ? post.attachments : [];
  for (let i = 0; i < atts.length; i++) {
    const att = atts[i];
    const sk = String(att && (att.storageKey || att.sha256) || "").trim();
    if (!sk) continue;
    const vname = pickVariant(att);
    const kind = inferKind(att, vname);
    const thumb = IMG + "/thumbnail/" + sk + "/preview.webp";
    let url = vname ? (CDN + "/media/" + sk + "/" + encodeURIComponent(vname)) : thumb;
    if (seen[url]) continue;
    seen[url] = true;
    media.push({
      type: kind,
      url: url,
      cover: thumb,
      name: String(att.originalFilename || "").trim(),
      headers: { "Referer": "https://cum.st/" }
    });
  }
  return media;
}

function normalizePostItem(post, service, creator) {
  const id = String(post.id || "").trim();
  const media = buildPostMedia(post);
  const key = service + "/" + creator + "/" + id;
  let cover = "";
  let vidCount = 0;
  let imgCount = 0;
  for (let i = 0; i < media.length; i++) {
    if (!cover) cover = media[i].cover || (media[i].type === "image" ? media[i].url : "");
    if (media[i].type === "video") vidCount++;
    else imgCount++;
  }
  const title = String(post.title || post.captionText || ("Post #" + id)).replace(/\s+/g, " ").trim();
  const parts = [];
  if (imgCount > 0) parts.push(imgCount + "图");
  if (vidCount > 0) parts.push(vidCount + "视频");
  const remarks = parts.join(" · ");

  postCache[key] = {
    id: key,
    title: title,
    cover: cover,
    coverHeaders: { "Referer": "https://cum.st/" },
    desc: String(post.captionText || "").trim(),
    media: media
  };

  return {
    id: key,
    title: title,
    cover: cover,
    coverHeaders: { "Referer": "https://cum.st/" },
    remarks: remarks,
    author: service + "/" + creator,
    tags: Array.isArray(post.tags) ? post.tags : []
  };
}

async function fetchCreatorPosts(service, creator, page, keyword) {
  const limit = 50;
  const offset = Math.max(0, (page - 1) * limit);
  const apiUrl = SITE + "/api/v1/" + encodeURIComponent(service) + "/user/" + encodeURIComponent(creator) + "/posts?limit=" + limit + "&offset=" + offset;
  const res = await host.http.request({
    url: apiUrl,
    method: "GET",
    headers: HEADERS,
    responseType: "json"
  });
  if (res.ok && res.body && Array.isArray(res.body.posts)) {
    const total = Number(res.body.total || res.body.posts.length || 0);
    const items = [];
    const kw = String(keyword || "").toLowerCase().trim();
    for (let i = 0; i < res.body.posts.length; i++) {
      const p = res.body.posts[i];
      const item = normalizePostItem(p, service, creator);
      const cached = postCache[item.id];
      if (!cached || cached.media.length === 0) continue;
      if (kw) {
        const hay = (item.title + " " + (cached.desc || "")).toLowerCase();
        if (hay.indexOf(kw) === -1) continue;
      }
      items.push(item);
    }
    const categories = [];
    const totalPages = Math.min(8, Math.ceil(total / limit));
    for (let pg = 1; pg <= totalPages; pg++) {
      categories.push({
        id: service + "/" + creator + ":" + pg,
        name: "第 " + pg + " 页",
        isHome: pg === 1
      });
    }
    return {
      categories: categories,
      items: items,
      page: page,
      hasMore: offset + limit < total
    };
  }

  // Fallback to HTML parsing when JSON API is unavailable.
  const pageUrl = SITE + "/creators/" + encodeURIComponent(service) + "/" + encodeURIComponent(creator);
  const htmlRes = await host.http.request({ url: pageUrl, method: "GET", headers: HEADERS, responseType: "text" });
  const doc = host.html.parse(htmlRes.body || "", pageUrl);
  const links = doc.select('a[href*="/post/"]') || [];
  const seen = Object.create(null);
  const items = [];
  for (let i = 0; i < links.length; i++) {
    const href = String(links[i].attr("href") || "");
    const m = href.match(/\/post\/([^/?#]+)/);
    if (!m) continue;
    const pid = m[1];
    const key = service + "/" + creator + "/" + pid;
    if (seen[key]) continue;
    seen[key] = true;
    const imgEl = links[i].selectFirst("img");
    const cover = imgEl ? host.url.resolve(pageUrl, imgEl.attr("src") || "") : "";
    const text = String(links[i].text() || "").replace(/\s+/g, " ").trim() || ("Post #" + pid);
    items.push({
      id: key,
      title: text,
      cover: cover,
      coverHeaders: { "Referer": "https://cum.st/" }
    });
  }
  return { categories: [], items: items, page: page, hasMore: false };
}

export default {
  async home() {
    const customUrl = host.settings && (host.settings.creator_url || host.settings.creator);
    const kw = String((host.settings && host.settings.keyword) || "").trim();
    const target = parseCreatorTarget(customUrl) || parseCreatorTarget(DEFAULT_CREATOR) || { service: "patreon", creator: "6255090" };
    activeService = target.service;
    activeCreator = target.creator;
    return await fetchCreatorPosts(activeService, activeCreator, 1, kw);
  },

  async category(args) {
    const rawId = String((args && args.id) || "");
    const parts = rawId.split(":");
    const target = parseCreatorTarget(parts[0]) || { service: activeService, creator: activeCreator };
    const pg = Math.max(1, parseInt(parts[1] || (args && args.page) || "1", 10) || 1);
    activeService = target.service;
    activeCreator = target.creator;
    return await fetchCreatorPosts(activeService, activeCreator, pg, "");
  },

  async search(args) {
    const kw = String((args && (args.keyword || args.query)) || "").trim();
    const target = parseCreatorTarget(kw);
    if (target) {
      activeService = target.service;
      activeCreator = target.creator;
      return await fetchCreatorPosts(activeService, activeCreator, 1, "");
    }
    return await fetchCreatorPosts(activeService, activeCreator, 1, kw);
  },

  async detail(args) {
    const key = String((args && args.id) || "").trim();
    if (postCache[key] && postCache[key].media && postCache[key].media.length > 0) {
      return postCache[key];
    }
    const segs = key.split("/");
    const service = segs.length >= 3 ? segs[0] : activeService;
    const creator = segs.length >= 3 ? segs[1] : activeCreator;
    const pid = segs.length >= 3 ? segs[2] : key;

    const apiUrl = SITE + "/api/v1/" + encodeURIComponent(service) + "/user/" + encodeURIComponent(creator) + "/post/" + encodeURIComponent(pid);
    const res = await host.http.request({
      url: apiUrl,
      method: "GET",
      headers: HEADERS,
      responseType: "json"
    });
    if (res.ok && res.body) {
      const post = res.body.post || res.body;
      normalizePostItem(post, service, creator);
      if (postCache[key]) return postCache[key];
    }

    // HTML fallback
    const postUrl = SITE + "/creators/" + encodeURIComponent(service) + "/" + encodeURIComponent(creator) + "/post/" + encodeURIComponent(pid);
    const htmlRes = await host.http.request({ url: postUrl, method: "GET", headers: HEADERS, responseType: "text" });
    const doc = host.html.parse(htmlRes.body || "", postUrl);
    const media = [];
    const seen = Object.create(null);
    const imgs = doc.select("img") || [];
    for (let i = 0; i < imgs.length; i++) {
      const src = host.url.resolve(postUrl, imgs[i].attr("src") || imgs[i].attr("data-src") || "");
      if (!src || /logo|avatar|header|favicon/i.test(src) || seen[src]) continue;
      seen[src] = true;
      media.push({ type: "image", url: src, headers: { "Referer": "https://cum.st/" } });
    }
    const vids = doc.select("video, source") || [];
    for (let i = 0; i < vids.length; i++) {
      const src = host.url.resolve(postUrl, vids[i].attr("src") || "");
      if (!src || seen[src]) continue;
      seen[src] = true;
      media.push({ type: "video", url: src, headers: { "Referer": "https://cum.st/" } });
    }
    return {
      id: key,
      title: "Post #" + pid,
      media: media
    };
  }
};
`
