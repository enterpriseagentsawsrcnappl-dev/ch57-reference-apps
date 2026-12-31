import { reply, type Routes } from './fetchMock';
import { APPS, CHECK_PASSING, HEALTH } from './fixtures';
import openapi from './openapi.fixture.json';

/** The API calls every page makes. Each test adds its own routes on top. */
export function baseRoutes(extra: Routes = []): Routes {
  // Routes passed in `extra` come first, so a test can override a default answer.
  return [
    ...extra,
    ['GET', '/health/ready', HEALTH],
    ['GET', '/v1/apps', APPS],
    ['GET', '/v1/checks/latest', reply({ code: 'not_found', message: 'no check has been run yet' }, 404)],
    ['GET', '/openapi.json', openapi],
    ['POST', '/v1/checks', CHECK_PASSING],
  ];
}
