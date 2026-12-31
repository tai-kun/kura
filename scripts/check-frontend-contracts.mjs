#!/usr/bin/env node
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { API } from "../frontend/node_modules/typescript/dist/api/sync/api.js";
import { SyntaxKind } from "../frontend/node_modules/typescript/dist/ast/index.js";
import * as is from "../frontend/node_modules/typescript/dist/ast/is.js";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoDir = path.resolve(__dirname, "..");
const frontendDir = path.join(repoDir, "frontend");
const frontendSrcDir = path.join(frontendDir, "src");
const localesDir = path.join(repoDir, "locales");

const UI_SDK_INPUT_NAMES = new Set(["Input", "Textarea"]);
const PLACEHOLDER_RE = /\{([a-zA-Z0-9_]+)\}/g;

function normalizeSlashes(filePath) {
  return filePath.replaceAll("\\", "/");
}

function isNonTestSourceFile(filePath) {
  const normalized = normalizeSlashes(filePath);
  const srcPrefix = `${normalizeSlashes(frontendSrcDir)}/`;
  if (!normalized.startsWith(srcPrefix)) {
    return false;
  }
  if (!normalized.endsWith(".ts") && !normalized.endsWith(".tsx")) {
    return false;
  }
  if (normalized.endsWith(".d.ts")) {
    return false;
  }
  return !/\.(test|spec)\.[cm]?tsx?$/.test(normalized);
}

function formatLocation(sf, node) {
  const rel = normalizeSlashes(path.relative(repoDir, sf.fileName));
  const { line } = sf.getLineAndCharacterOfPosition(node.getStart(sf));
  return `${rel}:${line + 1}`;
}

function unwrapExpression(expr) {
  let current = expr;
  while (current) {
    if (
      is.isParenthesizedExpression(current) ||
      is.isAsExpression(current) ||
      is.isNonNullExpression(current) ||
      is.isTypeAssertion(current) ||
      is.isSatisfiesExpression(current)
    ) {
      current = current.expression;
      continue;
    }
    break;
  }
  return current;
}

function collectUiSdkInputs(sf) {
  const names = new Set();
  for (const stmt of sf.statements) {
    if (!is.isImportDeclaration(stmt) || stmt.importClause?.isTypeOnly) {
      continue;
    }
    if (!is.isStringLiteral(stmt.moduleSpecifier)) {
      continue;
    }
    const spec = stmt.moduleSpecifier.text;
    if (spec !== "@ui-sdk/solid" && !spec.startsWith("@ui-sdk/solid/")) {
      continue;
    }
    const namedBindings = stmt.importClause?.namedBindings;
    if (!namedBindings || !is.isNamedImports(namedBindings)) {
      continue;
    }
    for (const el of namedBindings.elements) {
      if (el.isTypeOnly) {
        continue;
      }
      const importedName = el.propertyName ? el.propertyName.text : el.name.text;
      if (UI_SDK_INPUT_NAMES.has(importedName)) {
        names.add(el.name.text);
      }
    }
  }
  return names;
}

function getJsxAttributeMap(attributes) {
  const map = new Map();
  if (!attributes?.properties) {
    return map;
  }
  for (const prop of attributes.properties) {
    if (is.isJsxAttribute(prop) && is.isIdentifier(prop.name)) {
      map.set(prop.name.text, prop);
    }
  }
  return map;
}

function isStaticTruthyAttr(attr) {
  if (!attr) {
    return false;
  }
  if (!attr.initializer) {
    return true;
  }
  if (is.isJsxExpression(attr.initializer) && attr.initializer.expression) {
    const expr = unwrapExpression(attr.initializer.expression);
    return expr?.kind === SyntaxKind.TrueKeyword;
  }
  return false;
}

function isFunctionLikeExpr(expr) {
  const unwrapped = unwrapExpression(expr);
  return Boolean(
    unwrapped && (is.isArrowFunction(unwrapped) || is.isFunctionExpression(unwrapped)),
  );
}

function isDirectParamPropertyAccess(expr, paramName) {
  const unwrapped = unwrapExpression(expr);
  if (!unwrapped) {
    return false;
  }
  if (is.isPropertyAccessExpression(unwrapped) || is.isElementAccessExpression(unwrapped)) {
    let target = unwrapExpression(unwrapped.expression);
    while (target && (is.isPropertyAccessExpression(target) || is.isElementAccessExpression(target))) {
      target = unwrapExpression(target.expression);
    }
    return Boolean(target && is.isIdentifier(target) && target.text === paramName);
  }
  if (is.isBinaryExpression(unwrapped)) {
    return (
      isDirectParamPropertyAccess(unwrapped.left, paramName) ||
      isDirectParamPropertyAccess(unwrapped.right, paramName)
    );
  }
  if (is.isConditionalExpression(unwrapped)) {
    return (
      isDirectParamPropertyAccess(unwrapped.condition, paramName) ||
      isDirectParamPropertyAccess(unwrapped.whenTrue, paramName) ||
      isDirectParamPropertyAccess(unwrapped.whenFalse, paramName)
    );
  }
  if (is.isPrefixUnaryExpression(unwrapped)) {
    return isDirectParamPropertyAccess(unwrapped.operand, paramName);
  }
  return false;
}

function checkRule1(sf, sdkInputs, violations) {
  if (sdkInputs.size === 0) {
    return;
  }
  const visit = (node) => {
    if (is.isJsxOpeningElement(node) || is.isJsxSelfClosingElement(node)) {
      if (is.isIdentifier(node.tagName) && sdkInputs.has(node.tagName.text)) {
        const tag = node.tagName.text;
        const attrs = getJsxAttributeMap(node.attributes);
        const onInput = attrs.get("onInput");
        if (onInput) {
          violations.push(
            `${formatLocation(sf, onInput)}: ui-sdk-input-binding: <${tag}> from @ui-sdk/solid must not use onInput; use onValueChange.`,
          );
        }
        const valueAttr = attrs.get("value");
        const onValueChange = attrs.get("onValueChange");
        const onChange = attrs.get("onChange");
        const isStaticReadOnly =
          isStaticTruthyAttr(attrs.get("readOnly")) || isStaticTruthyAttr(attrs.get("readonly"));
        const isStaticDisabled = isStaticTruthyAttr(attrs.get("disabled"));
        if (valueAttr && !onValueChange && !((isStaticReadOnly || isStaticDisabled) && !onChange)) {
          violations.push(
            `${formatLocation(sf, valueAttr)}: ui-sdk-input-binding: Controlled <${tag}> with value={...} must specify onValueChange (unless statically readonly/disabled without onChange).`,
          );
        }
      }
    }
    node.forEachChild(visit);
  };
  visit(sf);
}

function checkVirtualListBody(sf, body, paramName, violations) {
  if (!body || !is.isBlock(body)) {
    return;
  }
  for (const stmt of body.statements) {
    if (!is.isVariableStatement(stmt)) {
      continue;
    }
    for (const decl of stmt.declarationList.declarations) {
      if (!decl.initializer || isFunctionLikeExpr(decl.initializer)) {
        continue;
      }
      if (isDirectParamPropertyAccess(decl.initializer, paramName)) {
        const varName = is.isIdentifier(decl.name) ? decl.name.text : "<destructured>";
        violations.push(
          `${formatLocation(sf, decl)}: virtual-list-row-snapshot: Declaration '${varName}' snapshots reactive item '${paramName}' property outside an arrow function/getter inside VirtualList.renderItem.`,
        );
      }
    }
  }
}

function checkRule2(sf, violations) {
  const visit = (node) => {
    if (is.isJsxOpeningElement(node) || is.isJsxSelfClosingElement(node)) {
      if (is.isIdentifier(node.tagName) && node.tagName.text === "VirtualList") {
        const attrs = getJsxAttributeMap(node.attributes);
        const renderItem = attrs.get("renderItem");
        if (renderItem?.initializer && is.isJsxExpression(renderItem.initializer)) {
          const fn = unwrapExpression(renderItem.initializer.expression);
          if (fn && (is.isArrowFunction(fn) || is.isFunctionExpression(fn))) {
            const firstParam = fn.parameters?.[0];
            if (firstParam && is.isIdentifier(firstParam.name)) {
              checkVirtualListBody(sf, fn.body, firstParam.name.text, violations);
            }
          }
        }
      }
    }
    node.forEachChild(visit);
  };
  visit(sf);
}

function flattenJson(obj, prefix = "", out = new Map()) {
  if (obj === null || typeof obj !== "object" || Array.isArray(obj)) {
    out.set(prefix, obj);
    return out;
  }
  for (const [key, value] of Object.entries(obj)) {
    const fullKey = prefix ? `${prefix}.${key}` : key;
    if (value !== null && typeof value === "object" && !Array.isArray(value)) {
      flattenJson(value, fullKey, out);
    } else {
      out.set(fullKey, value);
    }
  }
  return out;
}

function extractPlaceholders(value) {
  const tokens = new Set();
  if (typeof value !== "string") {
    return tokens;
  }
  for (const match of value.matchAll(PLACEHOLDER_RE)) {
    tokens.add(match[1]);
  }
  return tokens;
}

function checkRule3(violations) {
  const enPath = path.join(localesDir, "en.json");
  if (!fs.existsSync(enPath)) {
    violations.push(`locales/en.json:1: i18n-catalog-integrity: Baseline locale file not found.`);
    return;
  }
  const enData = flattenJson(JSON.parse(fs.readFileSync(enPath, "utf8")));
  const files = fs
    .readdirSync(localesDir)
    .filter((name) => name.endsWith(".json") && name !== "en.json")
    .sort();

  for (const file of files) {
    const rel = `locales/${file}`;
    const data = flattenJson(JSON.parse(fs.readFileSync(path.join(localesDir, file), "utf8")));
    for (const [key, enVal] of enData.entries()) {
      if (!data.has(key)) {
        violations.push(`${rel}:1: i18n-catalog-integrity: Missing key '${key}' (present in en.json).`);
        continue;
      }
      const targetVal = data.get(key);
      const enPlaceholders = [...extractPlaceholders(enVal)].sort();
      const targetPlaceholders = [...extractPlaceholders(targetVal)].sort();
      if (enPlaceholders.join(",") !== targetPlaceholders.join(",")) {
        violations.push(
          `${rel}:1: i18n-catalog-integrity: Placeholder mismatch for key '${key}': expected {${enPlaceholders.join("}, {")}}, got {${targetPlaceholders.join("}, {")}}.`,
        );
      }
    }
    for (const key of data.keys()) {
      if (!enData.has(key)) {
        violations.push(`${rel}:1: i18n-catalog-integrity: Extra key '${key}' (missing in en.json).`);
      }
    }
  }
}

function main() {
  const violations = [];
  const api = new API({ cwd: frontendDir });
  let checkedFiles = 0;
  try {
    const snapshot = api.createSnapshot({ openProjects: ["tsconfig.json"] });
    const project = snapshot.getProjects()[0];
    if (!project) {
      throw new Error("Failed to open frontend/tsconfig.json via TypeScript 7 API");
    }
    const program = project.program;
    for (const fileName of program.getSourceFileNames()) {
      if (!isNonTestSourceFile(fileName)) {
        continue;
      }
      const sf = program.getSourceFile(fileName);
      if (!sf) {
        continue;
      }
      checkedFiles += 1;
      const sdkInputs = collectUiSdkInputs(sf);
      checkRule1(sf, sdkInputs, violations);
      checkRule2(sf, violations);
    }
  } finally {
    api.close();
  }

  checkRule3(violations);

  if (violations.length > 0) {
    for (const violation of violations) {
      console.error(violation);
    }
    console.error(`\nFrontend contract check failed with ${violations.length} violation(s).`);
    process.exit(1);
  }

  console.log(`Frontend contracts passed (${checkedFiles} TS/TSX files + locales/*.json checked).`);
}

main();
