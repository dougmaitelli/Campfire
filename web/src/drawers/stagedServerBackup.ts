import { cancelBackupImport, type BackupImport } from "../api/backupImports";

// The route owns an idle draft. Once submitted, the save owns the token until
// publication and restore dispatch settle, even if the route unmounts first.
export class StagedServerBackup {
  private submission: Promise<void> | undefined;
  private releasing: Promise<void> | undefined;

  constructor(readonly preview: BackupImport) {}

  submit(save: () => Promise<void>): Promise<void> {
    return (this.submission ??= save().finally(() => {
      this.submission = undefined;
    }));
  }

  release(): Promise<void> {
    const remove = () => cancelBackupImport(this.preview.token);
    return (this.releasing ??= (
      this.submission ? this.submission.then(remove, remove) : remove()
    ).catch((cause) => {
      this.releasing = undefined;
      throw cause;
    }));
  }
}
