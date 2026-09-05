import { Injectable, inject } from '@angular/core';
import { SneatApiService } from '@sneat/api';
import {
  ICreateSplitusBillV1Request,
  ICreateSplitusBillV1Response,
  IGetSplitusBillV1Request,
  IGetSplitusBillV1Response,
  IListSplitusBillsV1Request,
  IListSplitusBillsV1Response,
  ISplitusBillServiceV1,
  parseCreateSplitusBillV1Response,
  parseGetSplitusBillV1Response,
  parseListSplitusBillsV1Response,
} from '@sneat/extension-splitus-contract';
import { Observable, map } from 'rxjs';

const API_ROOT = 'v0/api4splitus/bills';

@Injectable()
export class SplitusService implements ISplitusBillServiceV1 {
  private readonly sneatApiService = inject(SneatApiService);

  public createBill(
    request: ICreateSplitusBillV1Request,
  ): Observable<ICreateSplitusBillV1Response> {
    return this.sneatApiService
      .post<unknown>(`${API_ROOT}/create`, request)
      .pipe(map(parseCreateSplitusBillV1Response));
  }

  public getBill(
    request: IGetSplitusBillV1Request,
  ): Observable<IGetSplitusBillV1Response> {
    return this.sneatApiService
      .post<unknown>(`${API_ROOT}/get`, request)
      .pipe(map(parseGetSplitusBillV1Response));
  }

  public listBills(
    request: IListSplitusBillsV1Request,
  ): Observable<IListSplitusBillsV1Response> {
    return this.sneatApiService
      .post<unknown>(`${API_ROOT}/list`, request)
      .pipe(
        map((response) =>
          parseListSplitusBillsV1Response(response, request.pageSize),
        ),
      );
  }
}
