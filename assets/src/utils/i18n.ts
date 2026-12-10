// Vite 根绝对 glob（相对项目根解析，而非本文件所在目录）
// i18n/*.json 由原 TOML 词典一次性转换而来（不引入构建依赖）；
// Vite 对 JSON 默认返回 `{ default: obj }`，必须显式 `import: "default"`
// 才能拿到消息对象本身。
type Messages = Record<string, unknown>;

const rawI18n = import.meta.glob("/i18n/*.json", {
  eager: true,
  import: "default",
}) as Record<string, Messages>;

type LangCode = "ZH" | "EN" | "JP";

export const zhMessages: Messages = rawI18n["/i18n/zh.json"];
export const enMessages: Messages = rawI18n["/i18n/en.json"];
export const jpMessages: Messages = rawI18n["/i18n/jp.json"];

const embeddedLangs: Record<LangCode, Messages> = {
  ZH: zhMessages,
  EN: enMessages,
  JP: jpMessages,
};

const defaultMessages = zhMessages;
let messages: Messages = defaultMessages;
let currentLang: LangCode = "ZH";

function getPath(obj: any, path: string[]): any {
  let node = obj;
  for (const part of path) {
    if (node == null) return undefined;
    node = node[part];
  }
  return node;
}

/**
 * 根据路径查找翻译文本，支持参数替换
 * @param path - 翻译键路径，格式如 "timer.stopwatch"
 * @param params - 可选参数对象，用于替换文本中的 {key}
 */
export function t(path: string, params?: Record<string, string | number>): string {
  const parts = path.split(".");
  const val = (getPath(messages, parts) ?? getPath(defaultMessages, parts)) as
    | string
    | number
    | undefined;
  if (val == null) return path;
  const str = String(val);
  if (!params) return str;
  return Object.keys(params).reduce((acc, key) => acc.replace(`{${key}}`, String(params[key])), str);
}

/**
 * 设置当前语言，切换到内联的对应语言消息对象
 * @param lang - 语言代码，如 "ZH"、"EN"、"JP"
 */
export function setLanguage(lang: string): void {
  const upper = lang.toUpperCase() as LangCode;
  try {
    const next = embeddedLangs[upper];
    if (!next) throw new Error(`Unknown language: ${lang}`);
    messages = next;
    currentLang = upper;
  } catch (err) {
    console.error("Failed to load language", lang, err);
    messages = defaultMessages;
    currentLang = "ZH";
  }
}


/**
 * 获取当前语言代码
 * @returns 当前语言，如 "ZH"、"EN" 或 "JP"
 */
export function getCurrentLanguage(): LangCode {
  return currentLang;
}

/**
 * 获取当前语言的全部翻译数据
 * @returns Messages 对象，键为翻译路径，值为翻译文本
 */
export function getMessages(): Messages {
  return messages;
}
