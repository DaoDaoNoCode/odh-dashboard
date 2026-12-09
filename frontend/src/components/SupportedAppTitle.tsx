import React from 'react';
import { Button, CardTitle, Tooltip } from '@patternfly/react-core';
import type { OdhApplication } from '@odh-dashboard/k8s-core';
import { PRODUCT_IDENTITY_NAME } from '@odh-dashboard/ui-core/utilities/branding';
import { isRedHatSupported } from '#~/utilities/utils';

type SupportedAppTitleProps = {
  odhApp: OdhApplication;
  showProvider?: boolean;
};

const SupportedAppTitle: React.FC<SupportedAppTitleProps> = ({ odhApp, showProvider = false }) => {
  const title = odhApp.spec.displayName;
  const icon = (
    <span style={{ whiteSpace: 'nowrap' }}>
      <Tooltip content={`${PRODUCT_IDENTITY_NAME} certified and supported`}>
        <Button
          icon={
            <img
              data-testid="tooltip-img"
              style={{ marginLeft: 'var(--pf-t--global--spacer--xs)' }}
              src="../images/CheckStar.svg"
              alt={`${PRODUCT_IDENTITY_NAME} certified and supported`}
            />
          }
          variant="plain"
          style={{ padding: 0, verticalAlign: 'middle' }}
        />
      </Tooltip>
    </span>
  );

  return (
    <CardTitle>
      <span data-testid="cardtitle" style={{ verticalAlign: 'text-bottom' }}>
        {title}
      </span>
      {isRedHatSupported(odhApp) && icon}
      {showProvider && odhApp.spec.provider && (
        <div>
          <span className="odh-card__provider" data-testid="cardprovider">
            by {odhApp.spec.provider}
          </span>
        </div>
      )}
    </CardTitle>
  );
};

export default SupportedAppTitle;
