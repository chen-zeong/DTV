import { Settings2, Trash2, Upload } from "lucide-react";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ChangeEvent,
} from "react";
import { createPortal } from "react-dom";
import { usePortalHost } from "@/lib/portal";
import { BUILTIN_DANMU_FONTS, type DanmuFontOption } from "./danmuFonts";
import {
  DANMU_DURATION_MAX,
  DANMU_DURATION_MIN,
  DANMU_DURATION_STEP,
  DANMU_FONT_MAX,
  DANMU_FONT_MIN,
  DANMU_FONT_STEP,
  DANMU_OPACITY_MAX,
  DANMU_OPACITY_MIN,
  DANMU_OPACITY_STEP,
  formatDanmuArea,
  formatDanmuDuration,
  sanitizeDanmuFontSize,
  type DanmuTextStyle,
  type DanmuUserSettings,
} from "./danmuSettings";
import { cn } from "@/lib/cn";
import styles from "./DanmuSettingsControl.module.css";

interface DanmuSettingsControlProps {
  settings: DanmuUserSettings;
  onChange: (patch: Partial<DanmuUserSettings>) => void;
  /** 可选字体列表（内置 + 用户导入）；不传时只显示内置字体 */
  danmuFontOptions?: DanmuFontOption[];
  /** 导入一个自定义字体文件；失败时抛出可直接展示的错误 */
  onAddFont?: (file: File) => Promise<void>;
  /** 删除一个已导入的自定义字体 */
  onRemoveFont?: (id: string) => Promise<void>;
  supportsColor?: boolean;
  onOpenChange?: (open: boolean) => void;
}

function rangeFill(value: number, min: number, max: number): string {
  const percent = Math.max(0, Math.min(100, ((value - min) / (max - min)) * 100));
  return `linear-gradient(90deg, var(--player-accent) ${percent}%, var(--player-range-track, rgba(255,255,255,0.16)) ${percent}%)`;
}

const TEXT_STYLE_OPTIONS: Array<{ value: DanmuTextStyle; label: string }> = [
  { value: "shadow", label: "阴影" },
  { value: "stroke", label: "描边" },
  { value: "none", label: "无" },
];

/**
 * 控制栏里的弹幕设置入口（对齐 Tauri 老版）。
 *
 * 入口是纯图标；弹层是 17/20/28 的玻璃面板 + 原生 range/color 控件，
 * 结构、间距、数值显示与老版 xgplayer-danmu-settings-panel 一致。
 */
export function DanmuSettingsControl({
  settings,
  onChange,
  danmuFontOptions,
  onAddFont,
  onRemoveFont,
  supportsColor = false,
  onOpenChange,
}: DanmuSettingsControlProps) {
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const closeTimerRef = useRef<number | null>(null);
  /** 文件选择器打开期间禁止“鼠标离开就自动关闭”，否则选完字体面板已经没了 */
  const pinnedRef = useRef(false);
  const [fontBusy, setFontBusy] = useState(false);
  const [fontError, setFontError] = useState<string | null>(null);
  const portalHost = usePortalHost();
  const [pos, setPos] = useState<{
    left: number;
    bottom: number;
    width: number;
    maxHeight: number;
  } | null>(null);

  const setOpenState = useCallback(
    (next: boolean) => {
      if (!next) pinnedRef.current = false;
      setOpen(next);
      onOpenChange?.(next);
    },
    [onOpenChange],
  );

  const cancelClose = useCallback(() => {
    if (closeTimerRef.current != null) {
      window.clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  }, []);

  const scheduleClose = useCallback(() => {
    if (pinnedRef.current) return;
    cancelClose();
    closeTimerRef.current = window.setTimeout(() => {
      closeTimerRef.current = null;
      setOpenState(false);
    }, 220);
  }, [cancelClose, setOpenState]);

  const updatePosition = useCallback(() => {
    const rect = wrapRef.current?.getBoundingClientRect();
    if (!rect) return;
    const width = 248;
    const left = Math.max(8, Math.min(rect.right - width, window.innerWidth - width - 8));
    const bottom = Math.max(8, window.innerHeight - rect.top + 10);
    const maxHeight = Math.max(240, Math.min(560, rect.top - 20));
    setPos({ left, bottom, width, maxHeight });
  }, []);

  useLayoutEffect(() => {
    if (!open) return;
    updatePosition();
    window.addEventListener("resize", updatePosition);
    return () => window.removeEventListener("resize", updatePosition);
  }, [open, updatePosition]);

  useEffect(() => {
    return () => cancelClose();
  }, [cancelClose]);

  useEffect(() => {
    if (!open) return;
    const onDown = (event: MouseEvent) => {
      const target = event.target as Node;
      if (wrapRef.current?.contains(target) || panelRef.current?.contains(target)) return;
      setOpenState(false);
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") setOpenState(false);
    };
    document.addEventListener("mousedown", onDown);
    // 捕获阶段：xgplayer 的全局键盘插件会在 document 上 stopPropagation，
    // 冒泡阶段收不到 Escape，弹层就关不掉。
    window.addEventListener("keydown", onKey, true);
    return () => {
      document.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey, true);
    };
  }, [open, setOpenState]);

  const fontSize = sanitizeDanmuFontSize(parseInt(settings.fontSize, 10) || 20);
  const fontOptions = danmuFontOptions?.length ? danmuFontOptions : BUILTIN_DANMU_FONTS;
  const selectedFont = fontOptions.find((option) => option.id === settings.fontId) ?? fontOptions[0];
  const selectedIsCustom = selectedFont.custom;

  const openFontPicker = useCallback(() => {
    const input = fileInputRef.current;
    if (!input || fontBusy) return;
    setFontError(null);
    pinnedRef.current = true;
    cancelClose();
    const releasePin = () => {
      pinnedRef.current = false;
      window.removeEventListener("focus", releasePin);
    };
    // 文件选择器关闭后焦点会回到窗口；个别 WebView 不触发 focus，change 事件里也会解绑。
    window.addEventListener("focus", releasePin, { once: true });
    input.value = "";
    input.click();
  }, [cancelClose, fontBusy]);

  const handleFontFile = useCallback(
    async (event: ChangeEvent<HTMLInputElement>) => {
      const file = event.target.files?.[0] ?? null;
      event.target.value = "";
      if (!file || !onAddFont) {
        pinnedRef.current = false;
        return;
      }
      // 字体文件解析/入库期间保持面板打开
      pinnedRef.current = true;
      setFontBusy(true);
      setFontError(null);
      try {
        await onAddFont(file);
      } catch (error) {
        setFontError(error instanceof Error ? error.message : "添加字体失败");
      } finally {
        setFontBusy(false);
        pinnedRef.current = false;
      }
    },
    [onAddFont],
  );

  const handleRemoveFont = useCallback(async () => {
    if (!onRemoveFont || !selectedIsCustom || fontBusy) return;
    pinnedRef.current = true;
    setFontBusy(true);
    setFontError(null);
    try {
      await onRemoveFont(selectedFont.id);
    } catch (error) {
      setFontError(error instanceof Error ? error.message : "删除字体失败");
    } finally {
      setFontBusy(false);
      pinnedRef.current = false;
    }
  }, [fontBusy, onRemoveFont, selectedFont.id, selectedIsCustom]);

  return (
    <div className={styles.wrap} ref={wrapRef}>
      <button
        type="button"
        className={styles.trigger}
        onClick={() => setOpenState(!open)}
        onMouseEnter={() => {
          cancelClose();
          setOpenState(true);
        }}
        onMouseLeave={scheduleClose}
        aria-label="弹幕设置"
        aria-haspopup="dialog"
        aria-expanded={open}
        title="弹幕设置"
      >
        <Settings2 size={16} strokeWidth={2} />
      </button>

      {open &&
        pos &&
        createPortal(
          <div
            ref={panelRef}
            className={styles.panel}
            role="dialog"
            aria-label="弹幕设置"
            style={{
              left: pos.left,
              bottom: pos.bottom,
              width: pos.width,
              maxHeight: pos.maxHeight,
            }}
            onMouseEnter={cancelClose}
            onMouseLeave={scheduleClose}
          >
            <div className={styles.shell}>
              <div className={styles.body}>
                <div className={styles.rowColor}>
                  <span className={styles.label}>颜色</span>
                  <input
                    className={styles.colorInput}
                    type="color"
                    value={settings.color}
                    onChange={(e) => onChange({ color: e.target.value })}
                    aria-label="弹幕颜色"
                  />
                </div>

                <div className={styles.row}>
                  <span className={styles.label}>文字效果</span>
                  <div className={styles.segmented} role="radiogroup" aria-label="弹幕文字效果">
                    {TEXT_STYLE_OPTIONS.map((option) => {
                      const active = (settings.textStyle ?? "shadow") === option.value;
                      return (
                        <button
                          key={option.value}
                          type="button"
                          role="radio"
                          aria-checked={active}
                          className={cn(
                            styles.segmentedBtn,
                            active && styles.segmentedBtnActive,
                          )}
                          onClick={() => onChange({ textStyle: option.value })}
                        >
                          {option.label}
                        </button>
                      );
                    })}
                  </div>
                </div>

                <div className={styles.rowColor}>
                  <span className={styles.label}>
                    {(settings.textStyle ?? "shadow") === "stroke" ? "描边色" : "阴影色"}
                  </span>
                  <input
                    className={styles.colorInput}
                    type="color"
                    value={settings.strokeColor}
                    onChange={(e) => onChange({ strokeColor: e.target.value })}
                    aria-label="弹幕描边或阴影颜色"
                  />
                </div>

                {supportsColor && (
                  <div className={styles.rowColor}>
                    <span className={styles.label} title="开启后使用平台自带的弹幕颜色">
                      彩色弹幕
                    </span>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={settings.colorful}
                      aria-label="彩色弹幕"
                      title="使用平台自带的弹幕颜色（关闭则统一用上面的文字颜色）"
                      className={cn(styles.switch, settings.colorful && styles.switchOn)}
                      onClick={() => onChange({ colorful: !settings.colorful })}
                    >
                      <span className={styles.switchThumb} />
                    </button>
                  </div>
                )}

                <div className={styles.rowColor}>
                  <span
                    className={styles.label}
                    title="减少同时显示的弹幕和文字特效，改善低配设备流畅度"
                  >
                    低配模式
                  </span>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={settings.lowPerformance}
                    aria-label="低配弹幕模式"
                    title="减少同时显示的弹幕和文字特效，改善低配设备流畅度"
                    className={cn(styles.switch, settings.lowPerformance && styles.switchOn)}
                    onClick={() => onChange({ lowPerformance: !settings.lowPerformance })}
                  >
                    <span className={styles.switchThumb} />
                  </button>
                </div>

                <div className={styles.row}>
                  <label htmlFor="dtv-danmu-font-select">弹幕字体</label>
                  <div className={styles.fontRow}>
                    <select
                      id="dtv-danmu-font-select"
                      className={styles.fontSelect}
                      value={selectedFont.id}
                      onChange={(event) => onChange({ fontId: event.target.value })}
                      aria-label="弹幕字体"
                    >
                      {fontOptions.map((option) => (
                        <option key={option.id} value={option.id}>
                          {option.custom ? `${option.label}（自定义）` : option.label}
                        </option>
                      ))}
                    </select>
                    {onAddFont && (
                      <button
                        type="button"
                        className={styles.fontAddBtn}
                        onClick={openFontPicker}
                        disabled={fontBusy}
                        title="从本机导入 .ttf / .otf / .woff / .woff2 字体文件"
                      >
                        <Upload size={12} strokeWidth={2.2} />
                        {fontBusy ? "处理中…" : "添加字体"}
                      </button>
                    )}
                    {selectedIsCustom && onRemoveFont && (
                      <button
                        type="button"
                        className={styles.fontRemoveBtn}
                        onClick={() => void handleRemoveFont()}
                        disabled={fontBusy}
                        title="删除这个自定义字体"
                        aria-label="删除自定义字体"
                      >
                        <Trash2 size={12} strokeWidth={2.2} />
                      </button>
                    )}
                  </div>
                  <span
                    className={styles.fontPreview}
                    style={{ fontFamily: selectedFont.family }}
                  >
                    弹幕字体预览 Aa 123
                  </span>
                  {fontError && <p className={styles.fontError}>{fontError}</p>}
                  <p className={styles.fontHint}>
                    支持 .ttf / .otf / .woff / .woff2，单个不超过 40 MB；导入的字体只保存在本机。
                  </p>
                  <input
                    ref={fileInputRef}
                    type="file"
                    className={styles.fileInput}
                    accept=".ttf,.otf,.woff,.woff2,font/ttf,font/otf,font/woff,font/woff2"
                    onChange={(event) => void handleFontFile(event)}
                    tabIndex={-1}
                    aria-hidden="true"
                  />
                </div>

                <div className={styles.row}>
                  <label>
                    字号 <span className={styles.value}>{`${fontSize}px`}</span>
                  </label>
                  <input
                    className={styles.range}
                    type="range"
                    min={DANMU_FONT_MIN}
                    max={DANMU_FONT_MAX}
                    step={DANMU_FONT_STEP}
                    value={fontSize}
                    style={{ background: rangeFill(fontSize, DANMU_FONT_MIN, DANMU_FONT_MAX) }}
                    onChange={(e) =>
                      onChange({ fontSize: `${sanitizeDanmuFontSize(Number(e.target.value))}px` })
                    }
                  />
                </div>

                <div className={styles.row}>
                  <label>
                    速度{" "}
                    <span className={styles.value}>{formatDanmuDuration(settings.duration)}</span>
                  </label>
                  <input
                    className={styles.range}
                    type="range"
                    min={DANMU_DURATION_MIN}
                    max={DANMU_DURATION_MAX}
                    step={DANMU_DURATION_STEP}
                    value={settings.duration}
                    style={{
                      background: rangeFill(
                        settings.duration,
                        DANMU_DURATION_MIN,
                        DANMU_DURATION_MAX,
                      ),
                    }}
                    onChange={(e) => onChange({ duration: Number(e.target.value) })}
                  />
                </div>

                <div className={styles.row}>
                  <label>
                    显示区域 <span className={styles.value}>{formatDanmuArea(settings.area)}</span>
                  </label>
                  <input
                    className={styles.range}
                    type="range"
                    min={0.25}
                    max={1}
                    step={0.25}
                    value={settings.area}
                    style={{ background: rangeFill(settings.area, 0.25, 1) }}
                    onChange={(e) => onChange({ area: Number(e.target.value) })}
                  />
                </div>

                <div className={styles.row}>
                  <label>
                    透明度{" "}
                    <span className={styles.value}>{`${Math.round(settings.opacity * 100)}%`}</span>
                  </label>
                  <input
                    className={styles.range}
                    type="range"
                    min={DANMU_OPACITY_MIN}
                    max={DANMU_OPACITY_MAX}
                    step={DANMU_OPACITY_STEP}
                    value={settings.opacity}
                    style={{
                      background: rangeFill(settings.opacity, DANMU_OPACITY_MIN, DANMU_OPACITY_MAX),
                    }}
                    onChange={(e) => onChange({ opacity: Number(e.target.value) })}
                  />
                </div>
              </div>
            </div>
          </div>,
          portalHost,
        )}
    </div>
  );
}
