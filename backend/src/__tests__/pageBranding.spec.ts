import * as fs from 'fs';
import * as http from 'http';
import * as os from 'os';
import * as path from 'path';
import { AddressInfo } from 'net';
import { fastify, FastifyBaseLogger, FastifyInstance } from 'fastify';
import { brandPage, sidecarAddress } from '../utils/pageBranding';

/**
 * Spike validating RHAISTRAT-3163. The Node layer forwards rendered HTML to the core-bff sidecar and
 * uploads branding assets through that channel too. When branding is absent, or the sidecar cannot be
 * reached or responds too slowly, callers should get the same payload Node produced prior to this integration.
 */

type Behaviour = 'noBrand' | 'branded' | 'error' | 'slow' | 'slowAssets';

// Response headers returned by core-bff for branding assets (documented in core-bff brandingAssetHandler).
const ASSET_HEADERS = {
  'content-type': 'image/svg+xml',
  'x-content-type-options': 'nosniff',
  'content-security-policy': "default-src 'none'; style-src 'unsafe-inline'; sandbox",
  'cache-control': 'public, max-age=31536000, immutable',
};

const startFakeCoreBff = async (
  behaviour: () => Behaviour,
  seen: string[],
): Promise<http.Server> => {
  const server = http.createServer((req, res) => {
    seen.push(`${req.method} ${req.url}`);
    if (req.url?.startsWith('/branding/')) {
      if (behaviour() === 'slowAssets') {
        setTimeout(() => res.writeHead(200).end('<svg/>'), 5000).unref();
        return;
      }
      res.writeHead(200, ASSET_HEADERS);
      res.end('<svg/>');
      return;
    }
    let page = '';
    req.setEncoding('utf8');
    req.on('data', (c: string) => {
      page += c;
    });
    req.on('end', () => {
      switch (behaviour()) {
        case 'noBrand':
          res.writeHead(204).end();
          return;
        case 'branded':
          res.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' });
          res.end(page.replace('<head>', '<head><title>Acme</title>'));
          return;
        case 'error':
          res.writeHead(500).end();
          return;
        case 'slow':
        case 'slowAssets':
          setTimeout(() => res.writeHead(200).end('late'), 3000).unref();
      }
    });
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  return server;
};

const portOf = (server: http.Server): number => (server.address() as AddressInfo).port;

const quietLog = (): FastifyBaseLogger => ({ warn: jest.fn() } as unknown as FastifyBaseLogger);

describe('brandPage', () => {
  let server: http.Server;
  let behaviour: Behaviour;
  const seen: string[] = [];

  beforeAll(async () => {
    server = await startFakeCoreBff(() => behaviour, seen);
  });

  afterAll(() => {
    server.closeAllConnections();
    server.close();
  });

  const upstream = () => ({ upstream: `http://127.0.0.1:${portOf(server)}` });

  it('returns the page unchanged when core-bff has no brand', async () => {
    behaviour = 'noBrand';
    const log = quietLog();
    await expect(brandPage(upstream(), '<head></head>', log)).resolves.toBe('<head></head>');
    expect(log.warn).not.toHaveBeenCalled();
  });

  it('returns the page core-bff branded', async () => {
    behaviour = 'branded';
    await expect(brandPage(upstream(), '<head></head>', quietLog())).resolves.toBe(
      '<head><title>Acme</title></head>',
    );
  });

  it('falls back to the page on an error status', async () => {
    behaviour = 'error';
    const log = quietLog();
    await expect(brandPage(upstream(), 'page', log)).resolves.toBe('page');
    expect(log.warn).toHaveBeenCalled();
  });

  it('falls back to the page when core-bff is slow', async () => {
    behaviour = 'slow';
    const started = Date.now();
    await expect(brandPage(upstream(), 'page', quietLog(), 200)).resolves.toBe('page');
    expect(Date.now() - started).toBeLessThan(2000);
  });

  it('falls back to the page when core-bff is down', async () => {
    const closed = http.createServer();
    await new Promise<void>((resolve) => closed.listen(0, '127.0.0.1', resolve));
    const port = portOf(closed);
    await new Promise((resolve) => closed.close(resolve));
    await expect(
      brandPage({ upstream: `http://127.0.0.1:${port}` }, 'page', quietLog()),
    ).resolves.toBe('page');
  });
});

describe('sidecarAddress', () => {
  const target = {
    tls: true,
    service: { name: 'rhods-dashboard', namespace: 'apps', port: 8943 },
    local: { host: '127.0.0.1', port: 4100 },
  };
  const savedAppEnv = process.env.APP_ENV;

  const load = (appEnv: string | undefined): typeof sidecarAddress => {
    if (appEnv === undefined) {
      delete process.env.APP_ENV;
    } else {
      process.env.APP_ENV = appEnv;
    }
    jest.resetModules();
    // eslint-disable-next-line @typescript-eslint/no-var-requires
    return require('../utils/pageBranding').sidecarAddress;
  };

  afterAll(() => {
    if (savedAppEnv === undefined) {
      delete process.env.APP_ENV;
    } else {
      process.env.APP_ENV = savedAppEnv;
    }
  });

  it('reaches the sidecar in the same Pod, verified against the Service name', () => {
    expect(load('production')(target)).toEqual({
      upstream: 'https://127.0.0.1:8943',
      servername: 'rhods-dashboard.apps.svc.cluster.local',
    });
  });

  it('uses the local service in development', () => {
    expect(load('development')(target)).toEqual({ upstream: 'https://127.0.0.1:4100' });
  });
});

describe('root route with the core-bff sidecar', () => {
  let publicDir: string;
  let server: http.Server;
  let behaviour: Behaviour = 'noBrand';
  const seen: string[] = [];
  const saved = {
    staticDir: process.env.ODH_STATIC_DIR,
    mfConfig: process.env.MODULE_FEDERATION_CONFIG,
    appEnv: process.env.APP_ENV,
  };

  const restore = (key: string, value: string | undefined) => {
    if (value === undefined) {
      delete process.env[key];
    } else {
      process.env[key] = value;
    }
  };

  beforeAll(async () => {
    publicDir = fs.mkdtempSync(path.join(os.tmpdir(), 'odh-page-branding-'));
    fs.writeFileSync(
      path.join(publicDir, 'index.html'),
      '<!doctype html><html><head><script id="mf-remotes-json" type="application/json"><?- mfRemotesJson ?></script></head><body>app</body></html>',
    );
    server = await startFakeCoreBff(() => behaviour, seen);
  });

  afterAll(() => {
    server.closeAllConnections();
    server.close();
    fs.rmSync(publicDir, { recursive: true, force: true });
    restore('ODH_STATIC_DIR', saved.staticDir);
    restore('MODULE_FEDERATION_CONFIG', saved.mfConfig);
    restore('APP_ENV', saved.appEnv);
  });

  const buildApp = async (
    withCoreBff: boolean,
    port = portOf(server),
  ): Promise<FastifyInstance> => {
    jest.resetModules();
    process.env.ODH_STATIC_DIR = publicDir;
    // In development, proxy configuration points at localService so the test double can stand in for core-bff.
    process.env.APP_ENV = 'development';
    process.env.MODULE_FEDERATION_CONFIG = JSON.stringify([
      {
        name: 'testRemote',
        backend: {
          remoteEntry: '/remoteEntry.js',
          service: { name: 'test-service', namespace: 'test-namespace', port: 8080 },
        },
      },
      ...(withCoreBff
        ? [
            {
              name: 'coreBff',
              proxyService: [
                {
                  path: '/core-bff/api',
                  pathRewrite: '/api',
                  tls: false,
                  service: { name: 'odh-dashboard', namespace: 'test-namespace', port: 8943 },
                  localService: { host: '127.0.0.1', port },
                },
              ],
            },
          ]
        : []),
    ]);
    jest.doMock('../register-routes', () => ({
      registerPlugins: jest.fn().mockResolvedValue(undefined),
      registerRoutes: jest.fn(async (instance: FastifyInstance) => {
        // eslint-disable-next-line @typescript-eslint/no-var-requires
        await instance.register(require('../routes/root').default);
      }),
    }));
    // eslint-disable-next-line @typescript-eslint/no-var-requires
    const { initializeApp } = require('../app');
    const app = fastify();
    await app.register(initializeApp);
    await app.ready();
    return app;
  };

  const getPage = async (app: FastifyInstance) => {
    const response = await app.inject({ method: 'GET', url: '/projects' });
    await app.close();
    return response;
  };

  it('serves the same bytes and headers as today when no brand is mounted', async () => {
    const today = await getPage(await buildApp(false));
    behaviour = 'noBrand';
    const forwarded = await getPage(await buildApp(true));

    expect(forwarded.statusCode).toBe(200);
    expect(forwarded.body).toBe(today.body);
    expect(forwarded.headers['content-type']).toBe(today.headers['content-type']);
    expect(forwarded.headers['content-length']).toBe(today.headers['content-length']);
    expect(seen).toContain('POST /page-branding');
  });

  it('serves the page core-bff branded, with the remotes JSON still rendered by Node', async () => {
    behaviour = 'branded';
    const response = await getPage(await buildApp(true));

    expect(response.body).toContain('<head><title>Acme</title>');
    expect(response.body).toContain('/remoteEntry.js');
    expect(response.headers['content-type']).toBe('text/html; charset=utf-8');
  });

  it('serves the unbranded page when the sidecar is down', async () => {
    const today = await getPage(await buildApp(false));
    const closed = http.createServer();
    await new Promise<void>((resolve) => closed.listen(0, '127.0.0.1', resolve));
    const deadPort = portOf(closed);
    await new Promise((resolve) => closed.close(resolve));

    const response = await getPage(await buildApp(true, deadPort));
    expect(response.statusCode).toBe(200);
    expect(response.body).toBe(today.body);
  });

  it('forwards brand files to core-bff for GET only', async () => {
    const app = await buildApp(true);
    const asset = await app.inject({ method: 'GET', url: '/branding/logo-light.svg?v=abc123' });
    const post = await app.inject({ method: 'POST', url: '/branding/logo-light.svg?v=abc123' });
    const pageBranding = await app.inject({ method: 'POST', url: '/page-branding' });
    await app.close();

    expect(asset.statusCode).toBe(200);
    expect(asset.body).toBe('<svg/>');
    Object.entries(ASSET_HEADERS).forEach(([name, value]) => {
      expect(asset.headers[name]).toBe(value);
    });
    expect(seen).toContain('GET /branding/logo-light.svg?v=abc123');
    expect(post.statusCode).toBe(404);
    expect(pageBranding.statusCode).toBe(404);
  });

  it('gives up on a brand file the sidecar does not send in time', async () => {
    behaviour = 'slowAssets';
    const app = await buildApp(true);
    const started = Date.now();
    const asset = await app.inject({ method: 'GET', url: '/branding/logo-dark.svg?v=abc123' });
    const elapsed = Date.now() - started;
    await app.close();

    expect(asset.statusCode).toBeGreaterThanOrEqual(500);
    expect(elapsed).toBeLessThan(4000);
  });
});
