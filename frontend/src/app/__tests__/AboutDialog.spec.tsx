import React from 'react';
import { render, screen, within } from '@testing-library/react';
import '@testing-library/jest-dom';

import type {
  DashboardConfigKind,
  DataScienceClusterKindStatus,
  ManagementState,
  OperatorSubscriptionStatus,
} from '@odh-dashboard/k8s-core';
import { DataScienceStackComponent } from '@odh-dashboard/plugin-core/areas';
import { FetchState } from '@odh-dashboard/ui-core/hooks/useFetchState';
import { mockDashboardConfig } from '@odh-dashboard/k8s-core/__mocks__/mockDashboardConfig';
import { ClusterState, UserState } from '#~/redux/selectors/types';
import { useUser, useClusterInfo } from '#~/redux/selectors';
import { useAppContext } from '#~/app/AppContext';
import useFetchDscStatus from '#~/concepts/areas/useFetchDscStatus';
import { BuildStatus } from '#~/types';
import { StorageClassKind } from '#~/k8sTypes';
import AboutDialog from '#~/app/AboutDialog';
import { useWatchOperatorSubscriptionStatus } from '#~/utilities/useWatchOperatorSubscriptionStatus';
import { getAboutDialogText } from '#~/app/aboutDialogText';
import { mockPageBranding } from '#~/__mocks__/mockPageBranding';

jest.mock('#~/app/AppContext', () => ({
  __esModule: true,
  useAppContext: jest.fn(),
}));

jest.mock('#~/redux/selectors', () => ({
  ...jest.requireActual('#~/redux/selectors'),
  useUser: jest.fn(),
  useClusterInfo: jest.fn(),
}));

jest.mock('#~/concepts/areas/useFetchDscStatus', () => ({
  __esModule: true,
  default: jest.fn(),
}));

// The page brand is read once at import; the branded cases pass one to the real text builder.
jest.mock('#~/app/aboutDialogText', () => {
  const actual: typeof import('#~/app/aboutDialogText') =
    jest.requireActual('#~/app/aboutDialogText');
  return { ...actual, getAboutDialogText: jest.fn(actual.getAboutDialogText) };
});

jest.mock('#~/utilities/useWatchOperatorSubscriptionStatus', () => ({
  __esModule: true,
  useWatchOperatorSubscriptionStatus: jest.fn(),
}));

const useUserMock = jest.mocked(useUser);
const useAppContextMock = jest.mocked(useAppContext);
const useClusterInfoMock = jest.mocked(useClusterInfo);
const useFetchDscStatusMock = jest.mocked(useFetchDscStatus);
const useWatchOperatorSubscriptionStatusMock = jest.mocked(useWatchOperatorSubscriptionStatus);
const getAboutDialogTextMock = jest.mocked(getAboutDialogText);
const { getAboutDialogText: actualGetAboutDialogText }: typeof import('#~/app/aboutDialogText') =
  jest.requireActual('#~/app/aboutDialogText');

describe('AboutDialog', () => {
  const lastUpdated = new Date('2024-06-25T00:00:00Z');
  let dashboardConfig: DashboardConfigKind;
  let appContext: {
    buildStatuses: BuildStatus[];
    dashboardConfig: DashboardConfigKind;
    storageClasses: StorageClassKind[];
    isRHOAI: boolean;
    refreshDashboardConfig: jest.Mock;
  };
  let userInfo: UserState;
  const clusterInfo: ClusterState = { serverURL: 'https://test-server.com' };
  let dscStatus: DataScienceClusterKindStatus;
  let dscFetchStatus: FetchState<DataScienceClusterKindStatus>;
  let operatorSubscriptionStatus: OperatorSubscriptionStatus;
  let operatorSubscriptionFetchStatus: FetchState<OperatorSubscriptionStatus>;

  beforeEach(() => {
    dashboardConfig = mockDashboardConfig({});
    if (dashboardConfig.metadata) {
      dashboardConfig.metadata.namespace = 'odh-dashboard';
    }
    appContext = {
      buildStatuses: [],
      dashboardConfig,
      storageClasses: [],
      isRHOAI: false,
      refreshDashboardConfig: jest.fn(),
    };
    dscStatus = {
      components: {
        [DataScienceStackComponent.K_SERVE]: {
          releases: [
            {
              name: 'KServe',
              repoUrl: 'https://github.com/kserve/kserve',
              version: '1.12.0',
            },
          ],
        },
      },
      conditions: [],
      release: {
        // eslint-disable-next-line no-restricted-syntax
        name: 'Open Data Hub Operator',
        version: '1.0.1',
      },
    };
    dscFetchStatus = [dscStatus, true, undefined, () => Promise.resolve(dscStatus)];
    userInfo = {
      username: 'test-user',
      userID: '1234',
      isAdmin: false,
      isAllowed: true,
      userLoading: false,
      userError: null,
    };
    operatorSubscriptionStatus = {
      channel: 'fast',
      lastUpdated: lastUpdated.toISOString(),
    };
    operatorSubscriptionFetchStatus = [
      operatorSubscriptionStatus,
      true,
      undefined,
      () => Promise.resolve(operatorSubscriptionStatus),
    ];
  });

  it('should show the appropriate odh values', async () => {
    useAppContextMock.mockReturnValue(appContext);
    useUserMock.mockReturnValue(userInfo);
    useClusterInfoMock.mockReturnValue(clusterInfo);
    useFetchDscStatusMock.mockReturnValue(dscFetchStatus);
    useWatchOperatorSubscriptionStatusMock.mockReturnValue(operatorSubscriptionFetchStatus);

    render(<AboutDialog onClose={jest.fn()} />);

    const aboutText = await screen.findByTestId('about-text');
    const name = await screen.findByTestId('about-product-name');
    const version = await screen.findByTestId('about-version');
    const channel = await screen.findByTestId('about-channel');
    const accessLevel = await screen.findByTestId('about-access-level');
    const lastUpdate = await screen.findByTestId('about-last-update');
    const componentReleasesTable = await screen.findByTestId('component-releases-table');
    const componentReleasesTableHeader = await screen.findByTestId('component-releases-table');
    const componentReleasesTableRows = await screen.findAllByTestId('table-row-data');
    const displayedDate = new Date(lastUpdate.textContent);

    expect(aboutText.textContent).toContain('Open Data Hub');
    expect(name.textContent).toBe('Product version');
    expect(version.textContent).toBe('Open Data Hub Operator 1.0.1');
    expect(channel.textContent).toContain('fast');
    expect(accessLevel.textContent).toContain('Non-administrator');
    expect(displayedDate.toDateString()).toBe(lastUpdated.toDateString());
    // Component releases table checks
    expect(componentReleasesTable).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Components' })).toBeInTheDocument();
    expect(
      within(componentReleasesTableHeader).getByRole('columnheader', { name: 'Component' }),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('about-attribution')).not.toBeInTheDocument();
    expect(componentReleasesTableRows).not.toHaveLength(0);
    const hasComponentReleasesMetadata = componentReleasesTableRows.some(
      (row) => row.textContent.includes('KServe') && row.textContent.includes('1.12.0'),
    );
    expect(hasComponentReleasesMetadata).toBe(true);
  });

  it('should show the appropriate RHOAI values', async () => {
    if (dashboardConfig.metadata) {
      dashboardConfig.metadata.namespace = 'redhat-ods-applications';
    }
    appContext.isRHOAI = true;
    userInfo.isAdmin = true;
    if (dscStatus.release) {
      dscStatus.release.name = 'OpenShift AI Self-Managed';
    }
    useAppContextMock.mockReturnValue(appContext);
    useUserMock.mockReturnValue(userInfo);
    useClusterInfoMock.mockReturnValue(clusterInfo);
    useFetchDscStatusMock.mockReturnValue(dscFetchStatus);
    useWatchOperatorSubscriptionStatusMock.mockReturnValue(operatorSubscriptionFetchStatus);

    render(<AboutDialog onClose={jest.fn()} />);

    const aboutText = await screen.findByTestId('about-text');
    const name = await screen.findByTestId('about-product-name');
    const version = await screen.findByTestId('about-version');
    const channel = await screen.findByTestId('about-channel');
    const accessLevel = await screen.findByTestId('about-access-level');
    const lastUpdate = await screen.findByTestId('about-last-update');
    const componentReleasesTable = await screen.findByTestId('component-releases-table');
    const componentReleasesTableHeader = await screen.findByTestId('component-releases-table');
    const componentReleasesTableRows = await screen.findAllByTestId('table-row-data');
    const displayedDate = new Date(lastUpdate.textContent);

    expect(aboutText.textContent).toContain('OpenShift');
    expect(name.textContent).toBe('Product version');
    expect(version.textContent).toBe('OpenShift AI Self-Managed 1.0.1');
    expect(channel.textContent).toContain('fast');
    expect(accessLevel.textContent).toContain('Administrator');
    expect(displayedDate.toDateString()).toBe(lastUpdated.toDateString());
    // Component releases table checks
    expect(componentReleasesTable).toBeInTheDocument();
    expect(
      within(componentReleasesTableHeader).getByRole('columnheader', { name: 'Component' }),
    ).toBeInTheDocument();
    expect(componentReleasesTableRows).not.toHaveLength(0);
    const hasComponentReleasesMetadata = componentReleasesTableRows.some(
      (row) => row.textContent.includes('KServe') && row.textContent.includes('1.12.0'),
    );
    expect(hasComponentReleasesMetadata).toBe(true);
  });

  it.each<{ featureStore: ManagementState; dataRegistry: ManagementState }>([
    { featureStore: 'Managed', dataRegistry: 'Removed' },
    { featureStore: 'Removed', dataRegistry: 'Managed' },
    { featureStore: 'Removed', dataRegistry: 'Removed' },
    { featureStore: 'Managed', dataRegistry: 'Managed' },
  ])(
    'should show independent data components and the shared Feast release: Feature Store $featureStore / Data Registry $dataRegistry',
    ({ featureStore, dataRegistry }) => {
      const sharedDataManaged = featureStore === 'Managed' || dataRegistry === 'Managed';
      dscStatus.components = {
        ...dscStatus.components,
        [DataScienceStackComponent.FEAST_OPERATOR]: {
          managementState: sharedDataManaged ? 'Managed' : 'Removed',
          releases: [
            { name: 'Feast', version: '0.64.0', repoUrl: 'https://github.com/feast-dev/feast' },
          ],
        },
        [DataScienceStackComponent.FEATURE_STORE]: { managementState: featureStore },
        [DataScienceStackComponent.DATA_REGISTRY]: { managementState: dataRegistry },
      };
      useAppContextMock.mockReturnValue(appContext);
      useUserMock.mockReturnValue(userInfo);
      useClusterInfoMock.mockReturnValue(clusterInfo);
      useFetchDscStatusMock.mockReturnValue(dscFetchStatus);
      useWatchOperatorSubscriptionStatusMock.mockReturnValue(operatorSubscriptionFetchStatus);

      render(<AboutDialog onClose={jest.fn()} />);

      const table = within(screen.getByTestId('component-releases-table'));
      expect(table.queryAllByRole('cell', { name: 'Feature Store' })).toHaveLength(
        featureStore === 'Managed' ? 1 : 0,
      );
      expect(table.queryAllByRole('cell', { name: 'Data Registry' })).toHaveLength(
        dataRegistry === 'Managed' ? 1 : 0,
      );
      expect(table.queryAllByRole('cell', { name: 'Feast operator' })).toHaveLength(
        sharedDataManaged ? 1 : 0,
      );
      expect(table.queryAllByRole('link', { name: 'Feast' })).toHaveLength(
        sharedDataManaged ? 1 : 0,
      );
      expect(table.queryAllByRole('cell', { name: '0.64.0' })).toHaveLength(
        sharedDataManaged ? 1 : 0,
      );
    },
  );

  describe('on a branded page', () => {
    const renderBranded = (aboutText?: string) => {
      getAboutDialogTextMock.mockImplementation((options) =>
        actualGetAboutDialogText({
          ...options,
          brand: mockPageBranding({ appName: 'Acme AI', aboutText }),
          showRedHatAttribution: true,
          productIdentityName: 'Red Hat OpenShift AI',
        }),
      );
      useAppContextMock.mockReturnValue(appContext);
      useUserMock.mockReturnValue(userInfo);
      useClusterInfoMock.mockReturnValue(clusterInfo);
      useFetchDscStatusMock.mockReturnValue(dscFetchStatus);
      useWatchOperatorSubscriptionStatusMock.mockReturnValue(operatorSubscriptionFetchStatus);
      render(<AboutDialog onClose={jest.fn()} />);
    };

    afterEach(() => {
      getAboutDialogTextMock.mockImplementation(actualGetAboutDialogText);
    });

    it("should show the brand's About text with its line breaks, then the attribution", () => {
      renderBranded('Acme AI is our platform.\nAsk your administrator.\n\n<b>not bold</b>');

      expect(screen.getByRole('heading', { name: 'About' })).toBeInTheDocument();
      const aboutText = screen.getByTestId('about-text');
      expect(aboutText).toHaveTextContent('Acme AI is our platform.');
      expect(aboutText.querySelectorAll('br')).toHaveLength(3);
      expect(aboutText.querySelector('b')).toBeNull();
      expect(aboutText.textContent).toContain('<b>not bold</b>');
      expect(screen.getByTestId('about-attribution')).toHaveTextContent(
        'Based on Red Hat OpenShift AI',
      );
    });

    it('should show only the attribution when the brand has no About text', () => {
      renderBranded();

      expect(screen.queryByRole('heading', { name: 'About' })).not.toBeInTheDocument();
      expect(screen.queryByTestId('about-text')).not.toBeInTheDocument();
      expect(screen.getByTestId('about-attribution')).toHaveTextContent(
        'Based on Red Hat OpenShift AI',
      );
    });
  });

  it('should show subscription request failures', () => {
    const subscriptionError = new Error('subscription status unavailable');
    useAppContextMock.mockReturnValue(appContext);
    useUserMock.mockReturnValue(userInfo);
    useClusterInfoMock.mockReturnValue(clusterInfo);
    useFetchDscStatusMock.mockReturnValue(dscFetchStatus);
    useWatchOperatorSubscriptionStatusMock.mockReturnValue([
      operatorSubscriptionStatus,
      false,
      subscriptionError,
      () => Promise.resolve(operatorSubscriptionStatus),
    ]);

    render(<AboutDialog onClose={jest.fn()} />);

    expect(screen.getByText('Problem loading product information')).toBeInTheDocument();
    expect(screen.getByText('subscription status unavailable')).toBeInTheDocument();
  });
});
