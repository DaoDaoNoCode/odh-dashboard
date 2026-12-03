import { FastifyReply, FastifyRequest } from 'fastify';
import { getModuleFederationConfigs } from '@odh-dashboard/app-config';
import { DEV_MODE } from '../utils/constants';
import { errorHandler } from '../utils';
import { setNoStoreCacheHeaders } from '../utils/securityHeaders';
import { BrandPage, setupPageBranding } from '../utils/pageBranding';
import { KubeFastifyInstance } from '../types';

// The rendered value is placed in an application/json script element. Escape
// HTML-significant characters so configuration cannot terminate that element.
const escapeJsonForHtmlScript = (json: string): string =>
  json.replace(/</g, '\\u003c').replace(/>/g, '\\u003e').replace(/&/g, '\\u0026');

export default async (fastify: KubeFastifyInstance): Promise<void> => {
  let mfRemotesJson: string;
  let brandPage: BrandPage | undefined;
  try {
    const mfConfigs = getModuleFederationConfigs(DEV_MODE);
    const remotes = [
      ...mfConfigs
        .filter((c) => c.backend)
        .map((c) => ({
          name: c.name,
          remoteEntry: c.backend.remoteEntry,
        })),
    ];
    mfRemotesJson =
      remotes.length > 0 ? escapeJsonForHtmlScript(JSON.stringify(remotes)) : undefined;
    // RHAISTRAT-3163 POC: the core-bff sidecar applies the brand; see utils/pageBranding.ts.
    brandPage = await setupPageBranding(fastify, mfConfigs);
  } catch (e) {
    fastify.log.error(e, errorHandler(e));
  }

  // SPA shell under `/*` — not an API path, so set document cache policy here.
  fastify.get('/*', async (_: FastifyRequest, reply: FastifyReply) => {
    setNoStoreCacheHeaders(reply);
    if (!brandPage) {
      return reply.view('index.html', { mfRemotesJson });
    }
    const page = await fastify.view('index.html', { mfRemotesJson });
    return reply.type('text/html; charset=utf-8').send(await brandPage(page));
  });
};
