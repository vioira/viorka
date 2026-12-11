import { useCallback, useState } from 'react';
export function useLocalPage(defaultSize: number) {
  const [page, onPageChange] = useState(1);
  const [pageSize, setSize] = useState(defaultSize);
  const onPageSizeChange = useCallback((size: number) => {
    setSize(size);
    onPageChange(1);
  }, []);
  return { page, pageSize, onPageChange, onPageSizeChange };
}
