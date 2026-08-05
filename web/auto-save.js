// createAutoSaveController serializes draft writes and collapses rapid edits
// into one save. The save callback always reads the latest editor snapshot.
export function createAutoSaveController({ save, wait = 800, onPending = () => {} }) {
  let revision = 0;
  let committedRevision = 0;
  let generation = 0;
  let timer = null;
  let chain = Promise.resolve({ synced: true, skipped: true });
  let disposed = false;

  function clearTimer() {
    if (timer !== null) clearTimeout(timer);
    timer = null;
  }

  function schedule() {
    clearTimer();
    timer = setTimeout(() => {
      timer = null;
      void enqueue("auto");
    }, wait);
  }

  function markDirty() {
    if (disposed) return revision;
    revision += 1;
    onPending({ revision });
    schedule();
    return revision;
  }

  function enqueue(reason = "manual") {
    clearTimer();
    const requestedGeneration = generation;
    const run = async () => {
      if (disposed || requestedGeneration !== generation) return { synced: true, skipped: true };
      let result = { synced: true, skipped: true };
      while (committedRevision < revision && requestedGeneration === generation) {
        const targetRevision = revision;
        try {
          result = await save({ reason, revision: targetRevision });
        } catch (error) {
          result = { synced: false, error };
        }
        if (!result?.synced || requestedGeneration !== generation) return result;
        committedRevision = Math.max(committedRevision, targetRevision);
      }
      return result;
    };
    chain = chain.then(run, run);
    return chain;
  }

  function reset() {
    clearTimer();
    generation += 1;
    revision = 0;
    committedRevision = 0;
  }

  function dispose() {
    disposed = true;
    reset();
  }

  return {
    markDirty,
    flush: enqueue,
    reset,
    dispose,
    isDirty: () => committedRevision < revision,
  };
}
