import { readFileSync } from "node:fs";
import * as path from "node:path";
import Ajv2020, {
  type AnySchemaObject,
  type ErrorObject,
  type ValidateFunction,
} from "ajv/dist/2020.js";

export type JSONContractName =
  | "verify"
  | "inspect"
  | "render"
  | "notes-list"
  | "notes-clear"
  | "review-wait";

const SCHEMA_FILES: Readonly<Record<JSONContractName, string>> = {
  verify: "verify.schema.json",
  inspect: "inspect.schema.json",
  render: "render.schema.json",
  "notes-list": "notes-list.schema.json",
  "notes-clear": "notes-clear.schema.json",
  "review-wait": "review-wait.schema.json",
};

const SCHEMA_DIR = path.resolve(
  import.meta.dirname,
  "../../skills/excaly/references",
);

const ajv = new Ajv2020({ allErrors: true, strict: true });
// Module scope caches compiled validators for the lifetime of each Playwright worker.
const validators = new Map<JSONContractName, ValidateFunction>();

function compiledValidator(contract: JSONContractName): ValidateFunction {
  const cached = validators.get(contract);
  if (cached !== undefined) {
    return cached;
  }
  const schemaPath = path.join(SCHEMA_DIR, SCHEMA_FILES[contract]);
  const schema = JSON.parse(
    readFileSync(schemaPath, "utf8"),
  ) as AnySchemaObject;
  const validate = ajv.compile(schema);
  validators.set(contract, validate);
  return validate;
}

function errorFieldPath(error: ErrorObject): string {
  const base = error.instancePath === "" ? "/" : error.instancePath;
  const params = error.params as Record<string, unknown>;
  const missing =
    typeof params.missingProperty === "string"
      ? params.missingProperty
      : undefined;
  const extra =
    typeof params.additionalProperty === "string"
      ? params.additionalProperty
      : undefined;
  const property = missing ?? extra;
  if (property === undefined) {
    return base;
  }
  return base === "/" ? `/${property}` : `${base}/${property}`;
}

function formatContractError(error: ErrorObject): string {
  const message = error.message === undefined ? "" : ` ${error.message}`;
  return `${errorFieldPath(error)} (${error.keyword}):${message}`;
}

export function validateJSONContract(
  contract: JSONContractName,
  value: unknown,
  command: string,
): void {
  const validate = compiledValidator(contract);
  if (validate(value)) {
    return;
  }
  const details = (validate.errors ?? [])
    .map((error) => formatContractError(error))
    .join("; ");
  throw new Error(
    `JSON contract ${contract} failed for ${command}: ${details}`,
  );
}
