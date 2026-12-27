import { useParams, useNavigate } from 'react-router-dom';
import { ArrowLeft } from 'lucide-react';
import { OrderControlPanel } from '../components/orders/OrderControlPanel';

export function OrderDetailPage() {
  const { id } = useParams<{ id: string }>();
  const navigate = useNavigate();

  if (!id) {
    return (
      <div className="mx-auto max-w-4xl space-y-3">
        <button type="button" onClick={() => navigate('/orders')} className="pop-btn inline-flex items-center gap-1.5 bg-paper px-3 py-1.5 text-xs">
          <ArrowLeft className="h-4 w-4" /> Kembali
        </button>
        <div className="pop-card bg-danger-bg p-6 text-sm font-black text-danger">ID pesanan tidak valid.</div>
      </div>
    );
  }

  return <OrderControlPanel orderId={id} compact={false} />;
}
