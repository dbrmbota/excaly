export type ChromeTone = "neutral" | "info" | "success" | "warning" | "danger";

export const TONE_DOT_CLASS: Readonly<Record<ChromeTone, string>> = {
  neutral: "bg-tone-neutral",
  info: "bg-tone-info",
  success: "bg-tone-success",
  warning: "bg-tone-warning",
  danger: "bg-tone-danger",
};

export const TONE_BORDER_CLASS: Readonly<Record<ChromeTone, string>> = {
  neutral: "border-tone-neutral",
  info: "border-tone-info",
  success: "border-tone-success",
  warning: "border-tone-warning",
  danger: "border-tone-danger",
};

export const TONE_TEXT_CLASS: Readonly<Record<ChromeTone, string>> = {
  neutral: "text-tone-neutral",
  info: "text-tone-info",
  success: "text-tone-success",
  warning: "text-tone-warning",
  danger: "text-tone-danger",
};
