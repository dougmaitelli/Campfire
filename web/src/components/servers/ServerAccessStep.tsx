import { useTranslation } from "react-i18next";
import { ResourceLink } from "../navigation/ResourceLink";
import { useResourceLinks } from "../../routing/useResourceLinks";
import { FormField } from "../forms/FormField";
import { InlineMessage } from "../status/InlineMessage";
import { Button } from "../forms/Button";
import { UserSelect } from "../forms/UserSelect";
import { formatUserLabel } from "../../utils/formatUserLabel";
import { ContentState } from "../layout/ContentState";
import { useAuthentication } from "../../hooks/useAuthentication";
import type {
  AccessUser,
  DraftGrant,
  ServerAccess,
  User,
} from "../../api/access";
import { AccessGrantFields } from "../forms/AccessGrantFields";

interface Props {
  access: ServerAccess | null;
  accessError: string | null;
  onRetry: () => void;
  admin: boolean;
  existing: boolean;
  users: User[];
  ownerID: number;
  onOwnerChange: (id: number) => void;
  grantUsers: AccessUser[];
  previousOwner: AccessUser | undefined;
  grants: DraftGrant[];
  onGrantsChange: (grants: DraftGrant[], removed?: DraftGrant) => void;
}

export function ServerAccessStep({
  access,
  accessError,
  onRetry,
  admin,
  existing,
  users,
  ownerID,
  onOwnerChange,
  grantUsers,
  previousOwner,
  grants,
  onGrantsChange,
}: Props) {
  const { t } = useTranslation();
  const links = useResourceLinks();
  const session = useAuthentication().session;
  const owner = access?.owner;
  return accessError ? (
    <>
      <InlineMessage>{accessError}</InlineMessage>
      <Button className="page-inset" type="button" onClick={onRetry}>
        {t("serverDrawer.retry")}
      </Button>
    </>
  ) : !access ? (
    <ContentState
      loading
      compact
      loadingLabel={t("serverDrawer.loadingAccess")}
    />
  ) : (
    <div className="form-stack page-inset">
      {(admin || existing) && <h4>{t("serverDrawer.owner")}</h4>}
      {admin ? (
        <FormField
          label={t("serverDrawer.owner")}
          description={
            existing
              ? t(
                  "serverDrawer.changingTheOwnerRemovesThePreviousOwnerSImplicitAccess",
                )
              : t("serverDrawer.chooseWhoWillOwnThisServer")
          }
        >
          <UserSelect
            users={users.filter(
              (user) => !user.disabled || user.id === access.owner?.id,
            )}
            value={ownerID}
            onValueChange={onOwnerChange}
          />
        </FormField>
      ) : existing ? (
        <p>
          <ResourceLink href={owner ? links.user(owner.id) : undefined}>
            {owner
              ? formatUserLabel(owner)
              : (session?.username ?? t("serverDrawer.administratorManaged"))}
          </ResourceLink>
        </p>
      ) : null}
      <h4>{t("serverDrawer.accessGrants")}</h4>
      {previousOwner && (
        <p className="field-help">
          {t("serverDrawer.grantAfterTransfer", {
            owner: formatUserLabel(previousOwner),
          })}
        </p>
      )}
      <AccessGrantFields
        users={grantUsers}
        grants={grants}
        subjectRoles={access.subject_roles}
        accessRoles={access.roles}
        accessRoleLabel={t("common.serverAccessRole")}
        onChange={onGrantsChange}
      />
    </div>
  );
}
