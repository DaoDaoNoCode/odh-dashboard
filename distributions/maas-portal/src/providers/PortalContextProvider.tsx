import React from 'react';
import { DeploymentMode, ModularArchContextProvider, type ModularArchConfig } from 'mod-arch-core';
import { useLiveBrandingUpdates } from '@odh-dashboard/ui-core/utilities/liveBranding';
import HostApiProvider from './HostApiProvider';
import MaaSAuthzProvider from './MaaSAuthzProvider';
import PortalAreaContextProvider from './PortalAreaContextProvider';

const modularArchConfig: ModularArchConfig = {
  deploymentMode: DeploymentMode.Standalone,
  URL_PREFIX: `${process.env.BASE_PATH || ''}/maas`,
  BFF_API_VERSION: 'v1',
  // TODO: Remove this placeholder when mod-arch-core supports a namespace-free standalone setup.
  mandatoryNamespace: '__maas_grid__',
};

// The portal's core-bff brand read API, as the portal route reaches it (RHAISTRAT-3163 POC).
const PORTAL_BRAND_API_URL = `${process.env.BASE_PATH || ''}/core-bff/api/v1/branding/default`;

const PortalContextProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  // Open portal pages pick up a changed brand without a reload.
  useLiveBrandingUpdates(PORTAL_BRAND_API_URL);
  return (
    <ModularArchContextProvider config={modularArchConfig}>
      <HostApiProvider>
        <MaaSAuthzProvider>
          <PortalAreaContextProvider>{children}</PortalAreaContextProvider>
        </MaaSAuthzProvider>
      </HostApiProvider>
    </ModularArchContextProvider>
  );
};

export default PortalContextProvider;
