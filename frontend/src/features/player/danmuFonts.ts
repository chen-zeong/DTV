/**
 * 弹幕字体：内置常用中文字体 + 用户导入的自定义字体。
 *
 * 自定义字体文件保存在 IndexedDB（ArrayBuffer），进入播放页时通过 FontFace API
 * 注册到 document.fonts；设置里只持久化字体 id（danmuPrefs.fontId）。
 * 这样字体数据不会塞进 localStorage，也不会被局域网同步 / JSON 配置导出带着走。
 */

export const DEFAULT_DANMU_FONT_ID = "default";

export interface DanmuFontOption {
  id: string;
  label: string;
  /** 可直接用于 CSS / Canvas 的 font-family 栈 */
  family: string;
  custom: boolean;
}

export interface CustomDanmuFont {
  id: string;
  name: string;
  /** 注册到 document.fonts 的家族名（dtv-danmu-<uuid>） */
  family: string;
  data: ArrayBuffer;
  createdAt: number;
}

/** 单个字体文件上限，避免 IndexedDB 被超大文件撑爆 */
export const DANMU_FONT_MAX_BYTES = 40 * 1024 * 1024;
const ALLOWED_FONT_EXTENSIONS = [".ttf", ".otf", ".woff", ".woff2"];
const CUSTOM_FONT_ID_PREFIX = "custom:";

const FALLBACK_FAMILY =
  '"Segoe UI Variable Text", "Segoe UI", -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei UI", "Microsoft YaHei", "Noto Sans SC", system-ui, sans-serif';

export const BUILTIN_DANMU_FONTS: readonly DanmuFontOption[] = [
  { id: DEFAULT_DANMU_FONT_ID, label: "默认", family: FALLBACK_FAMILY, custom: false },
  {
    id: "microsoft-yahei",
    label: "微软雅黑",
    family: '"Microsoft YaHei", "微软雅黑", sans-serif',
    custom: false,
  },
  {
    id: "kaiti",
    label: "楷体",
    family: '"KaiTi", "楷体", "Kaiti SC", "STKaiti", serif',
    custom: false,
  },
  { id: "simhei", label: "黑体", family: '"SimHei", "黑体", sans-serif', custom: false },
  { id: "simsun", label: "宋体", family: '"SimSun", "宋体", serif', custom: false },
  { id: "fangsong", label: "仿宋", family: '"FangSong", "仿宋", serif', custom: false },
  { id: "dengxian", label: "等线", family: '"DengXian", "等线", sans-serif', custom: false },
  { id: "youyuan", label: "幼圆", family: '"YouYuan", "幼圆", sans-serif', custom: false },
  {
    id: "pingfang",
    label: "苹方",
    family: '"PingFang SC", "苹方-简", sans-serif',
    custom: false,
  },
  {
    id: "source-han-sans",
    label: "思源黑体",
    family: '"Source Han Sans SC", "Noto Sans CJK SC", "Noto Sans SC", sans-serif',
    custom: false,
  },
];

/** 把设置里的字体 id 解析成 CSS font-family 栈；未知 id 回退默认字体 */
export function resolveDanmuFontFamily(
  fontId: string,
  customFonts: readonly CustomDanmuFont[],
): string {
  const builtin = BUILTIN_DANMU_FONTS.find((option) => option.id === fontId);
  if (builtin) return builtin.family;
  const custom = customFonts.find((font) => font.id === fontId);
  if (custom) return `"${custom.family}", ${FALLBACK_FAMILY}`;
  return FALLBACK_FAMILY;
}

export function customFontToOption(font: CustomDanmuFont): DanmuFontOption {
  return {
    id: font.id,
    label: font.name,
    family: `"${font.family}", ${FALLBACK_FAMILY}`,
    custom: true,
  };
}

/* --------------------------------------------------------------- IndexedDB */

const FONT_DB_NAME = "dtv_danmu_fonts";
const FONT_DB_VERSION = 1;
const FONT_STORE = "fonts";

function openFontDb(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    if (typeof indexedDB === "undefined") {
      reject(new Error("当前环境不支持 IndexedDB，无法保存自定义字体"));
      return;
    }
    const request = indexedDB.open(FONT_DB_NAME, FONT_DB_VERSION);
    request.onupgradeneeded = () => {
      const db = request.result;
      if (!db.objectStoreNames.contains(FONT_STORE)) {
        db.createObjectStore(FONT_STORE, { keyPath: "id" });
      }
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error ?? new Error("无法打开字体数据库"));
    request.onblocked = () => reject(new Error("字体数据库被其它窗口占用"));
  });
}

function finishTransaction(transaction: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    transaction.oncomplete = () => resolve();
    transaction.onerror = () =>
      reject(transaction.error ?? new Error("字体数据库写入失败"));
    transaction.onabort = () =>
      reject(transaction.error ?? new Error("字体数据库操作被中止"));
  });
}

function toArrayBuffer(value: unknown): ArrayBuffer | null {
  if (value instanceof ArrayBuffer) return value;
  if (ArrayBuffer.isView(value)) {
    const view = value as ArrayBufferView;
    return view.buffer.slice(view.byteOffset, view.byteOffset + view.byteLength) as ArrayBuffer;
  }
  return null;
}

function normalizeCustomFont(value: unknown): CustomDanmuFont | null {
  if (!value || typeof value !== "object") return null;
  const record = value as Partial<CustomDanmuFont>;
  if (
    typeof record.id !== "string" ||
    !record.id.startsWith(CUSTOM_FONT_ID_PREFIX) ||
    typeof record.name !== "string" ||
    typeof record.family !== "string" ||
    !record.family ||
    typeof record.createdAt !== "number"
  ) {
    return null;
  }
  const data = toArrayBuffer(record.data);
  if (!data) return null;
  return {
    id: record.id,
    name: record.name,
    family: record.family,
    data,
    createdAt: record.createdAt,
  };
}

export async function listCustomDanmuFonts(): Promise<CustomDanmuFont[]> {
  const db = await openFontDb();
  try {
    const records = await new Promise<unknown[]>((resolve, reject) => {
      const transaction = db.transaction(FONT_STORE, "readonly");
      const request = transaction.objectStore(FONT_STORE).getAll();
      request.onsuccess = () => resolve(request.result as unknown[]);
      request.onerror = () => reject(request.error ?? new Error("读取自定义字体失败"));
    });
    return records
      .map(normalizeCustomFont)
      .filter((record): record is CustomDanmuFont => record !== null)
      .sort((a, b) => a.createdAt - b.createdAt);
  } finally {
    db.close();
  }
}

export async function saveCustomDanmuFont(font: CustomDanmuFont): Promise<void> {
  const db = await openFontDb();
  try {
    const transaction = db.transaction(FONT_STORE, "readwrite");
    transaction.objectStore(FONT_STORE).put(font);
    await finishTransaction(transaction);
  } finally {
    db.close();
  }
}

export async function deleteCustomDanmuFont(id: string): Promise<void> {
  const db = await openFontDb();
  try {
    const transaction = db.transaction(FONT_STORE, "readwrite");
    transaction.objectStore(FONT_STORE).delete(id);
    await finishTransaction(transaction);
  } finally {
    db.close();
  }
}

/* ----------------------------------------------------------- FontFace 注册 */

/** 已经注册到 document.fonts 的字体；页面内切换房间/重进播放页时不重复添加 */
const registeredFaces = new Map<string, FontFace>();

function makeFontId(): string {
  const uuid =
    typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
      ? crypto.randomUUID()
      : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
  return `${CUSTOM_FONT_ID_PREFIX}${uuid}`;
}

export async function registerCustomDanmuFont(font: CustomDanmuFont): Promise<void> {
  if (registeredFaces.has(font.id)) return;
  if (typeof FontFace === "undefined") {
    throw new Error("当前环境不支持自定义字体");
  }
  const face = new FontFace(font.family, font.data.slice(0), { display: "swap" });
  await face.load();
  document.fonts.add(face);
  registeredFaces.set(font.id, face);
}

export function unregisterCustomDanmuFont(id: string): void {
  const face = registeredFaces.get(id);
  if (!face) return;
  document.fonts.delete(face);
  registeredFaces.delete(id);
}

/**
 * 读取用户选择的字体文件 → 校验 → 注册到 document.fonts → 持久化到 IndexedDB。
 * 失败时抛出可直接展示给用户的中文错误。
 */
export async function importCustomDanmuFont(file: File): Promise<CustomDanmuFont> {
  const lowerName = file.name.toLowerCase();
  if (!ALLOWED_FONT_EXTENSIONS.some((extension) => lowerName.endsWith(extension))) {
    throw new Error("仅支持 .ttf / .otf / .woff / .woff2 字体文件");
  }
  if (file.size <= 0) throw new Error("字体文件为空");
  if (file.size > DANMU_FONT_MAX_BYTES) throw new Error("字体文件过大（最大 40 MB）");
  if (typeof FontFace === "undefined") {
    throw new Error("当前环境不支持自定义字体");
  }

  const data = await file.arrayBuffer();
  const id = makeFontId();
  const family = `dtv-danmu-${id.slice(CUSTOM_FONT_ID_PREFIX.length)}`;
  const baseName = file.name.replace(/\.[^.]+$/, "").trim();
  const name = (baseName || "自定义字体").slice(0, 48);

  const face = new FontFace(family, data.slice(0), { display: "swap" });
  try {
    await face.load();
  } catch {
    throw new Error("无法解析这个字体文件，请换一个有效的 .ttf / .otf / .woff / .woff2 文件");
  }

  const font: CustomDanmuFont = { id, name, family, data, createdAt: Date.now() };
  try {
    await saveCustomDanmuFont(font);
  } catch (error) {
    throw error instanceof Error ? error : new Error("保存字体失败");
  }
  document.fonts.add(face);
  registeredFaces.set(id, face);
  return font;
}
