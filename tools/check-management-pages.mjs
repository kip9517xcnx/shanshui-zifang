import { checkEdgeFixture } from './edge-fixture.mjs'

for (const name of ['browser-sites', 'routes-page', 'route-editor', 'resource-lists']) {
  await checkEdgeFixture(name)
}
