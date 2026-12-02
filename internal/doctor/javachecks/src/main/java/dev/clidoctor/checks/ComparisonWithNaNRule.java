package dev.clidoctor.checks;

import net.sourceforge.pmd.lang.java.ast.ASTExpression;
import net.sourceforge.pmd.lang.java.ast.ASTInfixExpression;
import net.sourceforge.pmd.lang.java.rule.AbstractJavaRulechainRule;

public final class ComparisonWithNaNRule extends AbstractJavaRulechainRule {
    public ComparisonWithNaNRule() {
        super(ASTInfixExpression.class);
    }

    @Override
    public Object visit(ASTInfixExpression comparison, Object data) {
        switch (comparison.getOperator()) {
            case EQ, NE, LT, GT, LE, GE -> {
                if (isNaN(comparison.getLeftOperand()) || isNaN(comparison.getRightOperand())) {
                    asCtx(data).addViolation(comparison);
                }
            }
        }
        return null;
    }

    private static boolean isNaN(ASTExpression operand) {
        return operand.getConstValue() instanceof Number value && Double.isNaN(value.doubleValue());
    }
}
