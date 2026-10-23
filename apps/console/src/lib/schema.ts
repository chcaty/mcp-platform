import type { JsonSchema, Tool } from "../model";

export function normalizedSchema(source: JsonSchema): JsonSchema {
  const alternative = [...(source.anyOf ?? []), ...(source.oneOf ?? [])]
    .find((item) => item.type !== "null");
  return alternative ? { ...source, ...alternative, description: source.description ?? alternative.description } : source;
}

export function schemaType(source: JsonSchema): string {
  const schema = normalizedSchema(source);
  const declared = Array.isArray(schema.type) ? schema.type.find((item) => item !== "null") : schema.type;
  if (declared) return declared;
  if (schema.properties) return "object";
  if (schema.enum?.length && schema.enum.every((item) => typeof item === "number")) return "number";
  return "string";
}

export function bytesToBase64(bytes: Uint8Array): string {
  const chunkSize = 32_768;
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(offset, offset + chunkSize));
  }
  return btoa(binary);
}

export async function fileToBase64(file: File): Promise<string> {
  return bytesToBase64(new Uint8Array(await file.arrayBuffer()));
}

export async function fileToDataUri(file: File): Promise<string> {
  const mediaType = file.type || "application/octet-stream";
  return `data:${mediaType};name=${encodeURIComponent(file.name)};base64,${await fileToBase64(file)}`;
}

export function isOpenAiFileParameter(tool: Tool | undefined, name: string): boolean {
  const parameters = tool?._meta?.["openai/fileParams"];
  return Array.isArray(parameters) && parameters.includes(name);
}

export function schemaProperties(tool?: Tool): { properties: Record<string, JsonSchema>; required: Set<string> } {
  const schema = (tool?.inputSchema ?? {}) as JsonSchema;
  return { properties: schema.properties ?? {}, required: new Set(schema.required ?? []) };
}

export function initialArguments(tool?: Tool): Record<string, unknown> {
  const result: Record<string, unknown> = {};
  for (const [name, source] of Object.entries(schemaProperties(tool).properties)) {
    const schema = normalizedSchema(source);
    if (schema.default !== undefined) result[name] = schema.default;
  }
  return result;
}
