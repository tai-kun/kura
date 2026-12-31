import { defineIgnorer, definePlugin } from "@mizchi/mutator";

function isObject(value: unknown): value is object {
  return typeof value === "object" && value !== null;
}

function isNamedNode(value: unknown, expectedType: string, expectedName: string): boolean {
  return (
    isObject(value) &&
    "type" in value &&
    value.type === expectedType &&
    "name" in value &&
    value.name === expectedName
  );
}

function isImportMetaObject(value: unknown): boolean {
  return (
    isObject(value) &&
    "type" in value &&
    value.type === "MetaProperty" &&
    "meta" in value &&
    isObject(value.meta) &&
    "name" in value.meta &&
    value.meta.name === "import" &&
    "property" in value &&
    isObject(value.property) &&
    "name" in value.property &&
    value.property.name === "meta"
  );
}

function isImportMetaUrl(node: unknown): boolean {
  return (
    isObject(node) &&
    "type" in node &&
    node.type === "MemberExpression" &&
    "object" in node &&
    isImportMetaObject(node.object) &&
    "property" in node &&
    isNamedNode(node.property, "Identifier", "url")
  );
}

function isStaticAssetUrlCall(node: unknown): boolean {
  return (
    isObject(node) &&
    "type" in node &&
    node.type === "NewExpression" &&
    "callee" in node &&
    isNamedNode(node.callee, "Identifier", "URL") &&
    "arguments" in node &&
    Array.isArray(node.arguments) &&
    node.arguments.length >= 2 &&
    isImportMetaUrl(node.arguments[1])
  );
}

export default definePlugin({
  name: "kura-vite-ignorer",
  ignorers: [
    defineIgnorer({
      name: "solid-jsx",
      shouldIgnore(node) {
        if (node.type === "JSXElement" || node.type === "JSXFragment") {
          return "JSX inside Solid reactive scopes";
        }
      },
    }),
    defineIgnorer({
      name: "vite-static-asset-url",
      shouldIgnore(node) {
        if (isStaticAssetUrlCall(node)) {
          return "Vite static new URL(..., import.meta.url)";
        }
      },
    }),
  ],
});
