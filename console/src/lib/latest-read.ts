export function createLatestRead() {
  let active: AbortController | null = null;

  function cancel() {
    const request = active;
    active = null;
    request?.abort();
  }

  return {
    cancel,
    get pending() {
      return active !== null;
    },
    async run<T>(
      load: (signal: AbortSignal) => Promise<T>,
      onSuccess: (result: T) => void,
      onFailure: (error: unknown) => void,
    ) {
      cancel();
      const request = new AbortController();
      active = request;
      let result: T;
      try {
        result = await load(request.signal);
      } catch (error) {
        if (!request.signal.aborted) onFailure(error);
        return;
      } finally {
        if (active === request) active = null;
      }
      if (!request.signal.aborted) onSuccess(result);
    },
  };
}
