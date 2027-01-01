import { useCallback, useEffect, useMemo, useState } from "react";
import {
  BUILTIN_DANMU_FONTS,
  customFontToOption,
  deleteCustomDanmuFont,
  importCustomDanmuFont,
  listCustomDanmuFonts,
  registerCustomDanmuFont,
  unregisterCustomDanmuFont,
  type CustomDanmuFont,
  type DanmuFontOption,
} from "./danmuFonts";

/**
 * 弹幕字体列表：内置字体 + IndexedDB 里的自定义字体。
 *
 * 进入播放页时把自定义字体注册到 document.fonts，并在移除时同步清理；
 * 注册是幂等的，切换房间/重进播放页不会重复添加。
 */
export function useDanmuFonts() {
  const [customFonts, setCustomFonts] = useState<CustomDanmuFont[]>([]);
  const [loaded, setLoaded] = useState(false);

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const fonts = await listCustomDanmuFonts();
        const usable: CustomDanmuFont[] = [];
        for (const font of fonts) {
          try {
            await registerCustomDanmuFont(font);
            usable.push(font);
          } catch (error) {
            console.warn("[danmu-font] 自定义字体加载失败", font.name, error);
          }
        }
        if (!cancelled) setCustomFonts(usable);
      } catch (error) {
        console.warn("[danmu-font] 读取自定义字体失败", error);
      } finally {
        if (!cancelled) setLoaded(true);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const addFont = useCallback(async (file: File): Promise<CustomDanmuFont> => {
    const font = await importCustomDanmuFont(file);
    setCustomFonts((prev) => [...prev, font]);
    return font;
  }, []);

  const removeFont = useCallback(async (id: string): Promise<void> => {
    await deleteCustomDanmuFont(id);
    unregisterCustomDanmuFont(id);
    setCustomFonts((prev) => prev.filter((font) => font.id !== id));
  }, []);

  const fontOptions = useMemo<DanmuFontOption[]>(
    () => [...BUILTIN_DANMU_FONTS, ...customFonts.map(customFontToOption)],
    [customFonts],
  );

  return { customFonts, fontOptions, loaded, addFont, removeFont };
}
