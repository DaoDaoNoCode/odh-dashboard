import * as React from 'react';
import { EmptyState, EmptyStateBody } from '@patternfly/react-core';
import { InfoCircleIcon } from '@patternfly/react-icons';
import { ApplicationsPage } from '@odh-dashboard/ui-core';
import { accessAllowedRouteHoC } from '#~/concepts/userSSAR/accessAllowedRouteHoC';
import useBrandingSettings from './hooks/useBrandingSettings';
import BrandingSettingsForm from './BrandingSettingsForm';
import { BRANDING_ACCESS_REVIEW } from './const';
import type { BrandingSettings as StoredBranding } from './types';

const BrandingSettings: React.FC = () => {
  const { settings, loaded, error, notAvailable, refreshFailed, refresh, setSettings } =
    useBrandingSettings();
  // Increments on save and reload to remount the form with the stored values; changes made
  // elsewhere reach the form through `stored` without a remount, so edits are not lost.
  const [formKey, setFormKey] = React.useState(0);
  // Set after a reset; the notice shows while no brand is stored. The page tracks no restart here.
  const [wasReset, setWasReset] = React.useState(false);
  // Set after a save on this page, so the status offers to reload the page with the new brand.
  const [wasSaved, setWasSaved] = React.useState(false);

  const onReload = React.useCallback(() => {
    refresh().then(() => setFormKey((c) => c + 1));
  }, [refresh]);

  const onCheckAgain = React.useCallback(() => {
    refresh();
  }, [refresh]);

  const onReset = React.useCallback(() => {
    setWasReset(true);
    setWasSaved(false);
    onReload();
  }, [onReload]);

  const onSaved = React.useCallback(
    (saved: StoredBranding) => {
      setWasReset(false);
      setWasSaved(true);
      setSettings(saved);
      setFormKey((c) => c + 1);
    },
    [setSettings],
  );

  return (
    <ApplicationsPage
      title="Branding"
      description="Set the product name, logos and tab icon of the dashboard and the MaaS portal."
      loaded={loaded}
      empty={notAvailable}
      loadError={notAvailable ? undefined : error}
      errorMessage="Unable to load the branding settings"
      emptyStatePage={
        <EmptyState
          headingLevel="h2"
          icon={InfoCircleIcon}
          titleText="Branding is set outside the dashboard"
          data-testid="branding-not-available"
        >
          <EmptyStateBody>
            The branding of this platform cannot be changed from the dashboard.
          </EmptyStateBody>
        </EmptyState>
      }
      provideChildrenPadding
    >
      {settings ? (
        <BrandingSettingsForm
          key={formKey}
          stored={settings}
          refreshFailed={refreshFailed}
          onCheckAgain={onCheckAgain}
          showResetNotice={wasReset && settings.status.state === 'None'}
          showReloadPage={wasSaved}
          onSaved={onSaved}
          onReload={onReload}
          onReset={onReset}
        />
      ) : null}
    </ApplicationsPage>
  );
};

export default accessAllowedRouteHoC(BRANDING_ACCESS_REVIEW)(BrandingSettings);
