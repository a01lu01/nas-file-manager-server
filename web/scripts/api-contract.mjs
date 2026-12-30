// Project only API Center parameter metadata. Never bundle the full admin/worker spec.
import { readFile, writeFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';

export function parameters(spec) {
  const result = {};
  const resolve = field => field?.$ref ? field.$ref.slice(2).split('/').reduce((v, k) => v[k], spec) : field;
  for (const [path, value] of Object.entries(spec.paths)) {
    if (!/^\/api\/v1\/(oa\/|nas\/|files(?:\/|$)|file-(copies|moves|deletions)$|transfer-tickets|direct\/|webhook-deliveries$|directories$|jobs|uploads|roots$|capabilities$|shares|videos\/\{id\}\/share\/revoke|(?:image|folder)-shares)/.test(path)) continue;
    for (const [method, op] of Object.entries(value)) {
      if (!op.responses) continue;
      const fields = [];
      for (const param of [...(value.parameters ?? []), ...(op.parameters ?? [])].map(resolve)) {
        fields.push([param.name, param.in, !!param.required, param.schema?.enum ?? []]);
      }
      const content = resolve(op.requestBody)?.content;
      if (content?.['application/octet-stream']) fields.push(['application/octet-stream', 'body', true, []]);
      function collect(schema, prefix = '') {
        for (const [name, def] of Object.entries(schema?.properties ?? {})) {
          fields.push([prefix + name, 'body', !!schema.required?.includes(name), def.enum ?? []]);
          collect(resolve(def), prefix + name + '.');
          if (def.items?.$ref === '#/components/schemas/AccountBatchInput' || def.items?.$ref === '#/components/schemas/IntakeItem' || def.items?.properties) {
            collect(resolve(def.items), prefix + name + '[].');
          }
        }
      }
      collect(resolve(content?.['application/json']?.schema));
      result[method.toUpperCase() + ' ' + path.slice(8)] = fields;
    }
  }
  return result;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const spec = JSON.parse(await readFile(new URL('../../internal/server/openapi.json', import.meta.url), 'utf8'));
  await writeFile(new URL('../src/api-fields.json', import.meta.url), JSON.stringify(parameters(spec), null, 1) + '\n');
}
