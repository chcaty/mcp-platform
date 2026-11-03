// Development-only exporter. Go services and tests consume committed JSON and
// never launch Node. Run with the pinned reference's tsx loader.
import fs from 'node:fs/promises';
import path from 'node:path';
import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';
import { execFileSync } from 'node:child_process';

const [tasksRoot, appsRoot, conformanceRoot, workspace] = process.argv.slice(2);
if (!workspace) throw new Error('usage: snapshot-mcp-reference.mjs tasks-root apps-root conformance-root workspace');
const commit = (root) => execFileSync('git', ['-C', root, 'rev-parse', 'HEAD'], { encoding: 'utf8' }).trim();
const pins = [
  [tasksRoot, '899c1bbc869567670093face3591b39c28ce3219'],
  [appsRoot, '82221c0c8ce7661efa6771c9d461511b1650495f'],
  [conformanceRoot, 'c37eec888e1c6ff140af79987a40008548b7cc5f'],
];
for (const [root, expected] of pins) {
  if (commit(root) !== expected) throw new Error(`Reference checkout ${root} is not pinned to ${expected}`);
  execFileSync('git', ['-C', root, 'diff', '--exit-code', 'HEAD', '--', 'src', 'schema', 'packages/ext-tasks/src', 'packages/ext-tasks/schema'], { stdio: 'pipe' });
}
const load = (file) => import(pathToFileURL(file).href);
const write = async (file, value) => {
  await fs.mkdir(path.dirname(file), { recursive: true });
  await fs.writeFile(file, JSON.stringify(value, null, 2) + '\n');
};

// SDK openObject closes over its object validator inside a transform. JSON
// Schema cannot express the transform, so expose that same validator for export.
// Custom JSON predicates become unconstrained JSON values; Go first serializes
// input as JSON, rejecting non-finite numbers, cycles, and non-JSON values.
const v2File = path.join(tasksRoot, 'packages/ext-tasks/src/core/v2/schemas.ts');
const exportFile = v2File.replace(/\.ts$/, '.export.ts');
let source = await fs.readFile(v2File, 'utf8');
source = source.replace(/const JsonObjectSchema = z\.custom[\s\S]*?\n\);/, 'const JsonObjectSchema = z.record(z.string(), z.unknown());');
source = source.replace(/const openObject = [\s\S]*?(?=const IconV2Schema)/, 'const openObject = (shape: z.ZodRawShape) => z.object(shape).catchall(JsonValueSchema);\n\n');
await fs.writeFile(exportFile, source);
try {
  const taskRequire = createRequire(path.join(tasksRoot, 'package.json'));
  const { z } = taskRequire('zod/v4');
  const ts = taskRequire('typescript');
  const apiInventory = (root, entrypoints) => {
    const entries = Object.fromEntries(Object.entries(entrypoints).map(([name, file]) => [name, path.join(root, file)]));
    const program = ts.createProgram(Object.values(entries), {
      target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.NodeNext,
      moduleResolution: ts.ModuleResolutionKind.NodeNext, skipLibCheck: true,
    });
    const checker = program.getTypeChecker();
    return Object.fromEntries(Object.entries(entries).map(([module, file]) => {
      const sourceFile = program.getSourceFile(file);
      const symbols = checker.getExportsOfModule(checker.getSymbolAtLocation(sourceFile));
      return [module, symbols.map((symbol) => {
        const original = symbol.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(symbol) : symbol;
        const declaration = original.declarations?.[0];
        return {
          name: symbol.name,
          kind: declaration ? ts.SyntaxKind[declaration.kind] : 'Unknown',
          source: declaration ? path.relative(root, declaration.getSourceFile().fileName).replaceAll('\\', '/') : null,
        };
      }).sort((left, right) => left.name.localeCompare(right.name))];
    }));
  };
  await write(path.join(workspace, 'docs/changes/mcp-sdk/upstream-api.json'), {
    tasks: { commit: commit(tasksRoot), modules: apiInventory(tasksRoot, {
      core: 'packages/ext-tasks/src/core/index.ts',
      'core/v1': 'packages/ext-tasks/src/core/v1/index.ts',
      'core/v2': 'packages/ext-tasks/src/core/v2/index.ts',
      client: 'packages/ext-tasks/src/client/index.ts',
      receiver: 'packages/ext-tasks/src/receiver/index.ts',
    }) },
    apps: { commit: commit(appsRoot), modules: apiInventory(appsRoot, { server: 'src/server/index.ts' }) },
  });
  const originalV2 = await load(v2File);
  const exportedV2 = await load(exportFile);
  const originalV1 = await load(path.join(tasksRoot, 'packages/ext-tasks/src/core/v1/schemas.ts'));
  const apps = await load(path.join(appsRoot, 'src/generated/schema.ts'));

  // Refinements are validation predicates and require explicit JSON Schema
  // equivalents. Both occur inside nested content/result schemas too.
  const refinements = (schema) => {
    if (!schema || typeof schema !== 'object') return;
    const props = schema.properties;
    if (props?.uri && props?.text && props?.blob) {
      schema.anyOf = [{ required: ['text'] }, { required: ['blob'] }];
    }
    if (props?.resultType?.const === 'input_required' && props?.requestState) {
      schema.anyOf = [{ required: ['inputRequests'] }, { required: ['requestState'] }];
    }
    for (const value of Object.values(schema)) {
      if (Array.isArray(value)) value.forEach(refinements);
      else if (value && typeof value === 'object') refinements(value);
    }
  };
  const convert = (entries) => Object.fromEntries(Object.entries(entries)
    .filter(([name, schema]) => name.endsWith('Schema') && schema?.safeParse)
    .map(([name, schema]) => {
      const json = z.toJSONSchema(schema, {
        io: 'input', unrepresentable: 'any',
        override({ zodSchema, jsonSchema }) {
          // Zod's optional-valued finite record accepts missing keys. Its
          // generic exporter currently requires them and exports undefined
          // as {}, which would also accept JSON null. Only strings exist on
          // the wire for McpUiStyles; remove that export-only mismatch.
          const definition = zodSchema._zod.def;
          const valueDefinition = definition.valueType?._zod.def;
          if (definition.type === 'record' && valueDefinition?.type === 'union' &&
              valueDefinition.options.length === 2 &&
              valueDefinition.options.some((option) => option._zod.def.type === 'string') &&
              valueDefinition.options.some((option) => option._zod.def.type === 'undefined')) {
            delete jsonSchema.required;
            jsonSchema.additionalProperties = { type: 'string' };
          }
        },
      });
      refinements(json);
      return [name, json];
    }));
  const taskSchemas = { v1: convert(originalV1), v2: convert(exportedV2) };
  // The dated protocol schema is authoritative for V2 wire validation. The
  // SDK exports five extra helper schemas and a separate V1 compatibility
  // boundary; retain those rather than assuming SDK acceptance is normative.
  const canonicalTaskPath = 'schema/2026-07-28/schema.json';
  const canonicalTasks = JSON.parse(await fs.readFile(path.join(tasksRoot, canonicalTaskPath), 'utf8'));
  const taskWireSchemas = { v1: taskSchemas.v1, v2: { ...taskSchemas.v2 } };
  for (const name of Object.keys(taskWireSchemas.v2)) {
    const definition = name.replace(/V2Schema$/, '');
    if (Object.hasOwn(canonicalTasks.$defs, definition)) {
      taskWireSchemas.v2[name] = { $ref: `#/$defs/${definition}` };
    }
  }
  const appSchemas = convert(apps);
  await write(path.join(workspace, 'packages/go-mcp-tasks/internal/taskwire/schemas.json'), {
    upstream: 'https://github.com/modelcontextprotocol/ext-tasks', commit: commit(tasksRoot),
    schemas: taskWireSchemas, canonicalSchema: canonicalTaskPath,
  });
  await fs.copyFile(path.join(tasksRoot, canonicalTaskPath),
    path.join(workspace, 'packages/go-mcp-tasks/internal/taskwire/schema-2026-07-28.json'));
  await write(path.join(workspace, 'packages/go-mcp-apps/schemas.json'), {
    upstream: 'https://github.com/modelcontextprotocol/ext-apps', commit: commit(appsRoot), schemas: { ui: appSchemas },
  });

  const resolve = (schema, root) => schema?.$ref?.startsWith('#/')
    ? schema.$ref.slice(2).split('/').reduce((value, key) => value[key], root) : schema;
  const sample = (schema, root = schema, depth = 0) => {
    schema = resolve(schema, root);
    if (depth > 12 || !schema) return null;
    if ('const' in schema) return schema.const;
    if (schema.enum) return schema.enum[0];
    if (schema.anyOf || schema.oneOf) {
      const base = { ...schema }; delete base.anyOf; delete base.oneOf;
      const branch = (schema.anyOf ?? schema.oneOf)[0];
      if (schema.type === 'object' && branch.required) return sample({ ...base, required: [...(base.required ?? []), ...branch.required] }, root, depth + 1);
      return sample(branch, root, depth + 1);
    }
    if (schema.allOf) return Object.assign({}, ...schema.allOf.map((item) => sample(item, root, depth + 1)));
    const type = Array.isArray(schema.type) ? schema.type[0] : schema.type;
    if (type === 'object') return Object.fromEntries((schema.required ?? []).map((key) => [key, sample(schema.properties?.[key] ?? {}, root, depth + 1)]));
    if (type === 'array') return [];
    if (type === 'string') return 'value';
    if (type === 'number' || type === 'integer') return Math.max(0, schema.minimum ?? 0);
    if (type === 'boolean') return false;
    return null;
  };
  const fixtures = (schemas, originals) => {
    const cases = [];
    for (const [name, schema] of Object.entries(schemas)) {
      const base = sample(schema);
      const add = (label, value) => cases.push({ schema: name, label, value, valid: originals[name].safeParse(value).success });
      add('sample', base);
      for (const value of [null, true, 0, '', [], {}]) add('top-level ' + JSON.stringify(value), value);
      const properties = schema.properties ?? Object.assign({}, ...(schema.allOf ?? []).map((item) => item.properties ?? {}));
      if (base && typeof base === 'object' && !Array.isArray(base)) {
        for (const [key, prop] of Object.entries(properties)) {
          const omitted = { ...base }; delete omitted[key]; add('omit ' + key, omitted);
          for (const value of [null, true, 0, '', [], {}, sample(prop, schema)]) add(key + '=' + JSON.stringify(value), { ...base, [key]: value });
        }
        add('extension fields', { ...base, 'vendor/extra': { preserved: [1, null, true] } });
      }
    }
    return cases;
  };
  await write(path.join(workspace, 'packages/go-mcp-tasks/testdata/upstream-schema-cases.json'), {
    // Generated SDK compatibility probes, not the upstream test suite. Their
    // expected acceptance comes from the unmodified pinned SDK's safeParse.
    commit: commit(tasksRoot), cases: ['v1', 'v2'].flatMap((generation) => fixtures(taskSchemas[generation], generation === 'v1' ? originalV1 : originalV2).map((test) => ({ generation, ...test }))),
  });
  await write(path.join(workspace, 'packages/go-mcp-apps/testdata/upstream-schema-cases.json'), {
    commit: commit(appsRoot), cases: fixtures(appSchemas, apps),
  });
  const registry = await load(path.join(conformanceRoot, 'src/scenarios/index.ts'));
  await write(path.join(workspace, 'packages/go-mcp-conformance/testdata/upstream-registry.json'), {
    commit: commit(conformanceRoot), roles: {
      server: registry.listClientScenarios().sort(),
      client: registry.listScenarios().sort(),
      'authorization-server': registry.listClientScenariosForAuthorizationServer().sort(),
    },
    versions: Object.fromEntries([
      ...registry.listClientScenarios(), ...registry.listScenarios(), ...registry.listClientScenariosForAuthorizationServer(),
    ].map((name) => [name, registry.getScenarioSpecVersions(name)])),
  });
  await fs.copyFile(path.join(tasksRoot, 'LICENSE'), path.join(workspace, 'packages/go-mcp-tasks/internal/taskwire/LICENSE.upstream'));
  await fs.copyFile(path.join(appsRoot, 'LICENSE'), path.join(workspace, 'packages/go-mcp-apps/LICENSE.upstream'));
  await fs.copyFile(path.join(tasksRoot, 'LICENSE'), path.join(workspace, 'packages/go-mcp-tasks/LICENSE.upstream'));
  await fs.copyFile(path.join(conformanceRoot, 'LICENSE'), path.join(workspace, 'packages/go-mcp-conformance/LICENSE.upstream'));
  const stateless = await load(path.join(conformanceRoot, 'src/mock-server/stateless.ts'));
  const fixtureCases = [];
  const fixtureCapabilities = { tools: {} };
  const supportedVersions = ['2026-07-28'];
  const fixtureBody = { jsonrpc: '2.0', id: 7, method: 'tools/list', params: { _meta: {
    'io.modelcontextprotocol/protocolVersion': '2026-07-28',
    'io.modelcontextprotocol/clientCapabilities': {},
  } } };
  const fixtureCase = (name, mutate) => {
    const request = { headers: { 'mcp-protocol-version': '2026-07-28' }, body: structuredClone(fixtureBody) };
    mutate(request);
    fixtureCases.push({ name, request, expected: stateless.validateStatelessRequest(request, fixtureCapabilities, supportedVersions) });
  };
  fixtureCase('valid-without-optional-client-info', () => {});
  fixtureCase('missing-version-header', (r) => { delete r.headers['mcp-protocol-version']; });
  fixtureCase('empty-version-header', (r) => { r.headers['mcp-protocol-version'] = ''; });
  fixtureCase('missing-params', (r) => { delete r.body.params; });
  fixtureCase('missing-meta', (r) => { delete r.body.params._meta; });
  fixtureCase('null-meta', (r) => { r.body.params._meta = null; });
  for (const key of ['io.modelcontextprotocol/protocolVersion', 'io.modelcontextprotocol/clientCapabilities']) {
    fixtureCase(`missing-${key}`, (r) => { delete r.body.params._meta[key]; });
    fixtureCase(`null-${key}`, (r) => { r.body.params._meta[key] = null; });
  }
  fixtureCase('mismatched-version', (r) => { r.body.params._meta['io.modelcontextprotocol/protocolVersion'] = '2025-11-25'; });
  for (const version of ['2025-11-25', 'draft', '2099-01-01']) {
    fixtureCase(`unsupported-${version}`, (r) => { r.headers['mcp-protocol-version'] = version; r.body.params._meta['io.modelcontextprotocol/protocolVersion'] = version; });
  }
  for (const method of ['server/discover', 'initialize', 'unknown/method', 'notifications/initialized']) {
    fixtureCase(method, (r) => { r.body.method = method; });
  }
  fixtureCase('missing-id', (r) => { delete r.body.id; });
  fixtureCase('string-id', (r) => { r.body.id = 'request'; });
  await write(path.join(workspace, 'packages/go-mcp-conformance/testdata/upstream-stateless-fixtures.json'), {
    commit: commit(conformanceRoot), capabilities: fixtureCapabilities, supportedVersions, cases: fixtureCases,
  });
  console.log(JSON.stringify({ tasks: Object.fromEntries(Object.entries(taskSchemas).map(([key, value]) => [key, Object.keys(value).length])), apps: Object.keys(appSchemas).length }));
} finally {
  await fs.unlink(exportFile);
}
