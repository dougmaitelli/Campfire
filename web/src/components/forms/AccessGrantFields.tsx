import i18n from "../../i18n";
import { useTranslation } from "react-i18next";
import { useState } from "react";
import type { AccessUser, DraftGrant, Role } from "../../api/access";
import { Button } from "./Button";
import { FormField } from "./FormField";
import { Select } from "./Select";
import { UserSelect } from "./UserSelect";
import "./access-grant-fields.css";
import { AccessGrantLabel } from "./AccessGrantLabel";

interface Props {
  grants: DraftGrant[];
  users: AccessUser[];
  subjectRoles: Role[];
  accessRoles: { id: number; name: string }[];
  accessRoleLabel?: string;
  onChange: (grants: DraftGrant[], removed?: DraftGrant) => void;
}

export function AccessGrantFields({
  grants,
  users,
  subjectRoles,
  accessRoles,
  accessRoleLabel,
  onChange,
}: Props) {
  const { t } = useTranslation();
  const [subject, setSubject] = useState("user");
  const [userID, setUserID] = useState(0);
  const user = users.find((item) => item.id === userID);
  const [roleID, setRoleID] = useState(subjectRoles[0]?.id ?? 0);
  const [accessID, setAccessID] = useState(accessRoles[0]?.id ?? 0);
  return (
    <div className="form-stack">
      <p className="field-help">
        {t("accessGrantFields.grantAccessToIndividualUsersOrEveryoneWithARole")}
      </p>
      {grants.length === 0 && (
        <p className="field-help">
          {t("accessGrantFields.noAccessGrantsAssigned")}
        </p>
      )}
      {grants.map((grant) => (
        <div
          className="access-member"
          key={
            grant.role_id === null
              ? `user:${grant.username}`
              : `role:${grant.role_id}`
          }
        >
          <span>
            <AccessGrantLabel grant={grant} />
            {grant.removalNeedsReview && (
              <span className="field-help">
                {" "}
                {t("accessGrantFields.reopenToRemove")}
              </span>
            )}
          </span>
          <Button
            type="button"
            variant="danger"
            disabled={grant.removalNeedsReview}
            onClick={() =>
              onChange(
                grants.filter((item) => item !== grant),
                grant,
              )
            }
          >
            {i18n.t("common.remove")}
          </Button>
        </div>
      ))}
      <FormField label={t("accessGrantFields.grantTo")}>
        <Select
          value={subject}
          onValueChange={(selectedValue) => setSubject(selectedValue)}
        >
          <option value="user">{t("common.user")}</option>
          <option value="role">{t("common.platformRole")}</option>
        </Select>
      </FormField>
      {subject === "user" ? (
        <FormField label={t("common.user")}>
          <UserSelect
            users={users}
            value={user?.id ?? 0}
            onValueChange={setUserID}
          />
        </FormField>
      ) : (
        <FormField label={t("common.platformRole")}>
          <Select
            value={roleID}
            onValueChange={(selectedValue) => setRoleID(Number(selectedValue))}
          >
            {subjectRoles.map((role) => (
              <option key={role.id} value={role.id}>
                {role.name}
              </option>
            ))}
          </Select>
        </FormField>
      )}
      {accessRoles.length > 1 && (
        <FormField
          label={accessRoleLabel ?? t("accessGrantFields.accessLevel")}
        >
          <Select
            value={accessID}
            onValueChange={(selectedValue) =>
              setAccessID(Number(selectedValue))
            }
          >
            {accessRoles.map((role) => (
              <option key={role.id} value={role.id}>
                {role.name}
              </option>
            ))}
          </Select>
        </FormField>
      )}
      <Button
        type="button"
        disabled={!accessID || (subject === "user" ? !user : !roleID)}
        onClick={() => {
          const level = accessRoles.find((role) => role.id === accessID);
          if (!level || (subject === "user" && !user)) return;
          const targetRole = subject === "role" ? roleID : null;
          const name = user?.username ?? "";
          const previous = grants.find((grant) =>
            targetRole === null
              ? grant.role_id === null &&
                grant.username.toLowerCase() === name.toLowerCase()
              : grant.role_id === targetRole,
          );
          const next: DraftGrant = {
            id: previous?.id ?? 0,
            ...(previous?.id && {
              originalAccessRoleID:
                previous.originalAccessRoleID ?? previous.access_role_id,
            }),
            removalNeedsReview: previous?.removalNeedsReview ?? false,
            user_id: targetRole === null ? (user?.id ?? null) : null,
            username: targetRole === null ? name : "",
            role_id: targetRole,
            role_name:
              subjectRoles.find((role) => role.id === targetRole)?.name ?? "",
            access_role_id: level.id,
            access_role: level.name,
          };
          onChange([...grants.filter((grant) => grant !== previous), next]);
          setUserID(0);
        }}
      >
        {t("accessGrantFields.addAccess")}
      </Button>
    </div>
  );
}
