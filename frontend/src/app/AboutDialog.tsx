import React, { useMemo } from 'react';
import { AboutModal, Alert, Bullseye, Spinner, Content } from '@patternfly/react-core';
import { Table, Thead, Tr, Th, Tbody, Td } from '@patternfly/react-table';
import type { DataScienceClusterComponentStatus } from '@odh-dashboard/k8s-core';
import { DataScienceStackComponentMap } from '@odh-dashboard/plugin-core/areas';
import { getDisplayProductName } from '@odh-dashboard/ui-core/utilities/branding';
import { useLiveBranding } from '@odh-dashboard/ui-core/utilities/liveBranding';
import { getDashboardLogoSrc } from '#~/utilities/brandLogo';
import { useUser, useClusterInfo } from '#~/redux/selectors';
import { useAppContext } from '#~/app/AppContext';
import useFetchDscStatus from '#~/concepts/areas/useFetchDscStatus';
import { useWatchOperatorSubscriptionStatus } from '#~/utilities/useWatchOperatorSubscriptionStatus';
import ExternalLink from '#~/components/ExternalLink';
import { useThemeContext } from './ThemeContext';
import { getAboutDialogText } from './aboutDialogText';

interface AboutDialogProps {
  onClose: () => void;
}

// Keeps the line breaks of a plain-text paragraph (an admin's brand About text) as <br> elements,
// so no custom white-space styling is needed and the text is only ever rendered as React text.
const renderLines = (text: string): React.ReactNode =>
  text.split('\n').map((line, index) => (
    // Lines have no identity of their own; the text is static while the dialog is open.
    // eslint-disable-next-line react/no-array-index-key
    <React.Fragment key={index}>
      {index > 0 ? <br /> : null}
      {line}
    </React.Fragment>
  ));

// The current commit hash of the latest code is printed to the console
// every time this dialog is opened.  it is not put on the
// dialog itself so as not to confuse users.
const AboutDialog: React.FC<AboutDialogProps> = ({ onClose }) => {
  const { isAdmin } = useUser();
  const { isRHOAI } = useAppContext();
  const { theme } = useThemeContext();
  const brand = useLiveBranding();
  const productName = getDisplayProductName(brand);
  const { serverURL } = useClusterInfo();
  const [dscStatus, loadedDsc, errorDsc] = useFetchDscStatus();
  const [subStatus, loadedSubStatus, errorSubStatus] = useWatchOperatorSubscriptionStatus();
  const error = errorDsc || errorSubStatus;
  const loading = (!errorDsc && !loadedDsc) || (!errorSubStatus && !loadedSubStatus);
  const { aboutText, attribution, version } = getAboutDialogText({
    isRHOAI,
    release: dscStatus?.release,
    brand,
  });

  // Group components by display name while merging releases
  const groupedComponents = useMemo(() => {
    const componentMap: Record<
      string,
      { releases: NonNullable<DataScienceClusterComponentStatus['releases']> } | undefined
    > = {};

    Object.entries(dscStatus?.components || {})
      .filter(([, details]) => details.managementState !== 'Removed') // Exclude components with 'Removed' state
      .forEach(([component, details]) => {
        const displayName = DataScienceStackComponentMap[component];
        if (!displayName) {
          return;
        } // Skip components without a mapped name

        // Initialize if not already present
        if (!componentMap[displayName]) {
          componentMap[displayName] = { releases: [] };
        }

        // Merge releases from components with the same display name
        if (details.releases) {
          componentMap[displayName].releases.push(...details.releases);
        }
      });

    // Sort components by display name
    const result = Object.entries(componentMap).toSorted((a, b) => a[0].localeCompare(b[0]));
    result.forEach(([, details]) => {
      // sort in place
      // eslint-disable-next-line no-restricted-properties
      details?.releases.sort((a, b) => a.name.localeCompare(b.name));
    });
    return result;
  }, [dscStatus?.components]);

  // Print commit hash only *once* when dialog opens (though since this is mounted twice; it prints out twice)
  // (to make it only show once we would need to use a reference; which is overkill)
  React.useEffect(() => {
    console.log('commit hash: ', __COMMIT_HASH__ || 'Unknown');
  }, []);

  return (
    <AboutModal
      className="odh-about-dialog"
      isOpen
      onClose={onClose}
      brandImageSrc={getDashboardLogoSrc(theme, brand)}
      brandImageAlt={`${productName} logo`}
      productName={productName}
      aria-label={productName}
      data-testid="odh-about-dialog"
    >
      {aboutText || attribution ? (
        <Content style={{ paddingBottom: 48 }}>
          {aboutText ? (
            <>
              <h4>About</h4>
              <p data-testid="about-text">{renderLines(aboutText)}</p>
            </>
          ) : null}
          {attribution ? <p data-testid="about-attribution">{attribution}</p> : null}
        </Content>
      ) : null}
      <Content>
        <div style={{ position: 'relative' }}>
          {loading ? (
            <Bullseye style={{ position: 'absolute', width: '100%' }}>
              <Spinner size="xl" />
            </Bullseye>
          ) : null}
          <Content component="dl" style={{ visibility: loading ? 'hidden' : 'visible' }}>
            <Content component="dt" data-testid="about-product-name">
              Product version
            </Content>
            <Content component="dd" data-testid="about-version">
              {version}
            </Content>
            <Content component="dt">Channel</Content>
            <Content component="dd" data-testid="about-channel">
              {subStatus?.channel || 'Unknown'}
            </Content>
            <Content component="dt">API server</Content>
            <Content component="dd" data-testid="about-server-url">
              {serverURL}
            </Content>
            <Content component="dt">User type</Content>
            <Content component="dd" data-testid="about-access-level">
              {isAdmin ? 'Administrator' : 'Non-administrator'}
            </Content>
            <Content component="dt">Last updated</Content>
            <Content component="dd" data-testid="about-last-update">
              {subStatus?.lastUpdated
                ? new Date(subStatus.lastUpdated).toLocaleString(undefined, {
                    dateStyle: 'long',
                  })
                : 'Unknown'}
            </Content>
          </Content>

          {/* Component Releases Section */}
          <Content
            style={{
              paddingTop: 48,
              visibility: loading ? 'hidden' : 'visible',
            }}
          >
            <h4>Components</h4>
            {groupedComponents.length > 0 ? (
              // TODO: Replace with the TableBase component https://issues.redhat.com/browse/RHOAIENG-31246
              <Table aria-label="Component Releases Table" data-testid="component-releases-table">
                <Thead>
                  <Tr data-testid="table-row-title">
                    <Th modifier="wrap">Component</Th>
                    <Th modifier="wrap">Upstream component</Th>
                    <Th modifier="wrap">Upstream version</Th>
                  </Tr>
                </Thead>
                <Tbody>
                  {groupedComponents.map(([displayName, details]) =>
                    details?.releases && details.releases.length > 0 ? (
                      details.releases.map((release, index) => (
                        <Tr key={`${displayName}-${index}`} data-testid="table-row-data">
                          {index === 0 ? (
                            <Td rowSpan={details.releases.length}>{displayName}</Td>
                          ) : null}
                          <Td
                            style={{
                              paddingInlineStart: 'var(--pf-v6-c-table--cell--Padding--base)',
                            }}
                          >
                            {release.repoUrl ? (
                              <ExternalLink text={release.name} to={release.repoUrl} />
                            ) : (
                              release.name
                            )}
                          </Td>
                          <Td>{release.version}</Td>
                        </Tr>
                      ))
                    ) : (
                      <Tr key={displayName}>
                        <Td>{displayName}</Td>
                        <Td>-</Td>
                        <Td>-</Td>
                      </Tr>
                    ),
                  )}
                </Tbody>
              </Table>
            ) : (
              <p>No installed components</p>
            )}
          </Content>
        </div>
        {error ? (
          <Alert
            style={{ marginTop: 'var(--pf-t--global--spacer--lg)' }}
            variant="danger"
            title="Problem loading product information"
          >
            {error.message}
          </Alert>
        ) : null}
      </Content>
    </AboutModal>
  );
};

export default AboutDialog;
