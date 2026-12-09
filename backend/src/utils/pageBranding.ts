import http from 'http';
import https from 'https';
import type { FastifyBaseLogger } from 'fastify';
import type { ModuleFederationConfig } from '@odh-dashboard/app-config';
import { KubeFastifyInstance } from '../types';
import { getTrustedCAs } from './caBundles';
import { DEV_MODE } from './constants';
import { getServiceUpstream, ProxyUndiciOptions, registerProxy } from './proxy';

/**
 * The Node backend does not stamp pages itself—it hands rendered HTML to the
 * core-bff sidecar for branding and routes brand-asset requests there. When the sidecar has no
 * brand, errors, or exceeds its deadline, callers receive the same HTML Node already produced.
 */

/** Proxy path that reaches the core-bff sidecar colocated in the dashboard Pod. */
export const CORE_BFF_API_PATH = '/core-bff/api';
/** Sidecar-only branding endpoint; Node never forwards browser traffic to it. */
const PAGE_BRANDING_PATH = '/page-branding';
/** URL prefix for content-hashed brand files originating at core-bff. */
export const BRANDING_ASSET_PREFIX = '/branding';
export const PAGE_BRANDING_TIMEOUT_MS = 1000;
/**
 * A brand file request may wait for core-bff's catch-up read of the brand (catchUpTimeout, 1 s, in
 * distributions/core-bff/bff/internal/api/branding_live.go); keep this clearly above that.
 */
export const BRANDING_ASSET_TIMEOUT_MS = 2000;
const POD_LOCAL_HOST = '127.0.0.1';
const MAX_PAGE_CHARS = 4 * 1024 * 1024;

export type BrandPage = (page: string) => Promise<string>;

type SidecarTarget = {
  tls?: boolean;
  service: { name: string; namespace: string; port: number | string };
  local?: { host?: string; port?: number | string };
};

export type SidecarAddress = { upstream: string; servername?: string };

/**
 * Builds the address for this Pod's core-bff sidecar using loopback so requests remain local. For
 * HTTPS, SNI matches the in-cluster Service FQDN that the serving certificate targets. Under
 * DEV_MODE, resolution follows the same local-service target pattern as other proxies.
 */
export const sidecarAddress = (target: SidecarTarget): SidecarAddress => {
  if (DEV_MODE) {
    return { upstream: getServiceUpstream(target) };
  }
  const { name, namespace, port } = target.service;
  const scheme = target.tls !== false ? 'https' : 'http';
  return {
    upstream: `${scheme}://${POD_LOCAL_HOST}:${port}`,
    servername: `${name}.${namespace}.svc.cluster.local`,
  };
};

/**
 * For `/core-bff/api`, proxy over loopback to this Pod's core-bff rather than through the Service.
 * With more than one dashboard replica, a request sent through the Service can reach another Pod's
 * core-bff, so a save and the read that follows it can land on different Pods. Other paths keep the
 * Service address.
 */
export const podLocalProxyOptions = (
  path: string,
  target: SidecarTarget,
): { upstream: string; undici: ProxyUndiciOptions } | undefined => {
  if (path !== CORE_BFF_API_PATH) {
    return undefined;
  }
  const sidecar = sidecarAddress(target);
  return { upstream: sidecar.upstream, undici: { connect: { servername: sidecar.servername } } };
};

/** Posts HTML to core-bff; on success returns branded markup, otherwise the unmodified input page. */
export const brandPage = (
  sidecar: SidecarAddress,
  page: string,
  log: FastifyBaseLogger,
  timeoutMs = PAGE_BRANDING_TIMEOUT_MS,
): Promise<string> =>
  new Promise((resolve) => {
    let settled = false;
    const finish = (result: string, skipReason?: string) => {
      if (settled) {
        return;
      }
      settled = true;
      if (skipReason) {
        log.warn(`Page branding skipped, serving the page unbranded: ${skipReason}`);
      }
      resolve(result);
    };
    const url = new URL(PAGE_BRANDING_PATH, sidecar.upstream);
    const isTls = url.protocol === 'https:';
    const body = Buffer.from(page, 'utf8');
    const req = (isTls ? https : http).request(
      url,
      {
        method: 'POST',
        headers: { 'Content-Type': 'text/html; charset=utf-8', 'Content-Length': body.length },
        // Enforce one timeout over the entire request so a sluggish sidecar cannot delay the page.
        signal: AbortSignal.timeout(timeoutMs),
        ...(isTls ? { ca: getTrustedCAs(), servername: sidecar.servername } : {}),
      },
      (res) => {
        if (res.statusCode === 204) {
          res.resume();
          finish(page);
          return;
        }
        if (res.statusCode !== 200) {
          res.resume();
          finish(page, `core-bff answered ${res.statusCode}`);
          return;
        }
        let branded = '';
        res.setEncoding('utf8');
        res.on('data', (chunk: string) => {
          branded += chunk;
          if (branded.length > MAX_PAGE_CHARS) {
            req.destroy(new Error('branded page too large'));
          }
        });
        res.on('end', () => finish(branded));
        res.on('error', (e) => finish(page, e.message));
      },
    );
    req.on('error', (e) => finish(page, e.message));
    req.end(body);
  });

/**
 * Pulls core-bff from module federation settings. A hit wires brand-asset proxying plus the page
 * branding callback; a miss returns undefined and branding remains turned off.
 */
export const setupPageBranding = async (
  fastify: KubeFastifyInstance,
  configs: ModuleFederationConfig[],
): Promise<BrandPage | undefined> => {
  const coreBff = configs
    .flatMap((config) => config.proxyService ?? [])
    .find((proxy) => proxy.path === CORE_BFF_API_PATH);
  if (!coreBff) {
    return undefined;
  }
  const target = {
    tls: coreBff.tls,
    service: { ...coreBff.service, namespace: coreBff.service.namespace ?? process.env.OC_PROJECT },
    local: coreBff.localService,
  };
  const sidecar = sidecarAddress(target);
  await registerProxy(fastify, {
    ...target,
    prefix: BRANDING_ASSET_PREFIX,
    rewritePrefix: BRANDING_ASSET_PREFIX,
    httpMethods: ['GET', 'HEAD'],
    upstream: sidecar.upstream,
    undici: {
      headersTimeout: BRANDING_ASSET_TIMEOUT_MS,
      bodyTimeout: BRANDING_ASSET_TIMEOUT_MS,
      connect: { servername: sidecar.servername, timeout: BRANDING_ASSET_TIMEOUT_MS },
    },
  });
  return (page) => brandPage(sidecar, page, fastify.log);
};
