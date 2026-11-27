/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type {
  ColumnDef,
  ColumnFiltersState,
  OnChangeFn,
  PaginationState,
  RowSelectionState,
  Table,
  TableOptions,
} from '@tanstack/react-table'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTablePage,
  DataTableToolbar,
  type DataTablePageProps,
  useDataTable,
} from '@/components/data-table'
import { ErrorState } from '@/components/error-state'

import type { PromotionPage } from '../types'

export function PromotionTable<T>(props: {
  columns: ColumnDef<T>[]
  page: PromotionPage<T> | undefined
  pagination: PaginationState
  onPaginationChange: OnChangeFn<PaginationState>
  loading: boolean
  fetching: boolean
  toolbarProps?: DataTablePageProps<T>['toolbarProps']
  error?: boolean
  onRetry?: () => void
  emptyTitle?: string
  emptyDescription?: string
  columnFilters?: ColumnFiltersState
  onColumnFiltersChange?: OnChangeFn<ColumnFiltersState>
  enableRowSelection?: TableOptions<T>['enableRowSelection']
  rowSelection?: RowSelectionState
  onRowSelectionChange?: OnChangeFn<RowSelectionState>
  getRowId?: TableOptions<T>['getRowId']
  renderBulkActions?: (table: Table<T>) => ReactNode
  showMobileBulkActions?: boolean
  mobileProps?: DataTablePageProps<T>['mobileProps']
}) {
  const { t } = useTranslation()
  const { table } = useDataTable({
    columns: props.columns,
    data: props.page?.items ?? [],
    totalCount: props.page?.total ?? 0,
    pagination: props.pagination,
    onPaginationChange: (updater) => {
      if (!props.fetching) props.onPaginationChange(updater)
    },
    onColumnFiltersChange: props.onColumnFiltersChange,
    columnFilters: props.columnFilters,
    manualPagination: true,
    manualFiltering: true,
    enableSorting: false,
    enableRowSelection: props.enableRowSelection ?? false,
    rowSelection: props.rowSelection,
    onRowSelectionChange: props.onRowSelectionChange,
    getRowId: props.getRowId,
  })
  const toolbar = props.toolbarProps ? (
    <DataTableToolbar table={table} {...props.toolbarProps} />
  ) : null
  if (props.error) {
    return (
      <div className='space-y-3'>
        {toolbar}
        <ErrorState
          title={t('Failed to load Promotion Star data')}
          onRetry={props.onRetry}
        />
      </div>
    )
  }
  return (
    <DataTablePage
      table={table}
      columns={props.columns}
      toolbar={toolbar}
      isLoading={props.loading}
      isFetching={props.fetching}
      emptyTitle={props.emptyTitle ?? t('No records')}
      emptyDescription={props.emptyDescription}
      fixedHeight={false}
      paginationInFooter={false}
      bulkActions={props.renderBulkActions?.(table)}
      showMobileBulkActions={props.showMobileBulkActions}
      mobileProps={props.mobileProps}
    />
  )
}
